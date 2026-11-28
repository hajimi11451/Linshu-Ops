package opencode

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/hajimi11451/Linshu-Ops/internal/agent"
	"github.com/hajimi11451/Linshu-Ops/internal/monitor"
	"github.com/hajimi11451/Linshu-Ops/internal/sshclient"
	"github.com/hajimi11451/Linshu-Ops/internal/store"
	"github.com/hajimi11451/Linshu-Ops/internal/workspace"
)

// RunInput describes one user turn executed via the on-demand OpenCode runtime.
type RunInput struct {
	Session         *store.ServerSession
	Query           string
	Target          sshclient.Target
	ApprovalMode    string
	ApprovedCommand string // non-empty when resuming immediately after one-time user approval
	ApprovedSudo    bool
}

// Runtime adapts OpenCode v2.2.5 to Linshu-Ops's agent.RunResult & WebSocket event stream.
type Runtime struct {
	mgr       *Manager
	mcp       *MCPGateway
	store     *store.Store
	monitor   *monitor.Service
	workspace *workspace.Manager
}

func NewRuntime(mgr *Manager, mcp *MCPGateway, st *store.Store, mon *monitor.Service, ws *workspace.Manager) *Runtime {
	return &Runtime{
		mgr:       mgr,
		mcp:       mcp,
		store:     st,
		monitor:   mon,
		workspace: ws,
	}
}

func (r *Runtime) Manager() *Manager    { return r.mgr }
func (r *Runtime) Gateway() *MCPGateway { return r.mcp }

// Run executes one isolated turn inside the server's dedicated workspace using on-demand OpenCode.
func (r *Runtime) Run(ctx context.Context, in RunInput, emit agent.EventSink) agent.RunResult {
	if emit == nil {
		emit = func(map[string]any) {}
	}
	sess := in.Session
	if sess == nil {
		return agent.RunResult{Reply: "缺少隔离会话上下文"}
	}

	// 1. Refresh per-server isolated workspace (AGENTS.md + server.json + notes/)
	realtime := r.monitor.GetRealtime(sess.ServerIP)
	wsDir, err := r.workspace.EnsureWorkspace(sess.UserID, sess.ServerIP, realtime)
	if err != nil {
		return agent.RunResult{Reply: "准备服务器隔离工作目录失败：" + err.Error()}
	}

	// 2. Lazily boot on-demand `opencode serve`
	emit(map[string]any{
		"type":    "ops_progress",
		"stage":   "agent_think",
		"message": "正在连接按需 OpenCode 引擎（独立工作目录已隔离）...",
	})
	release, err := r.mgr.Acquire(ctx)
	if err != nil {
		emit(map[string]any{"type": "task_failed", "error": err.Error()})
		return agent.RunResult{Reply: "启动 OpenCode 引擎失败：" + err.Error()}
	}
	defer release()

	client := NewClient(r.mgr.BaseURL(), r.mgr.ServerPassword())

	// 3. Ensure an OpenCode session exists strictly inside this server's workspaceDir
	ocSessionID := strings.TrimSpace(sess.OpenCodeSessionID)
	if ocSessionID != "" {
		if _, err := client.ListMessages(ctx, ocSessionID, wsDir); err != nil {
			ocSessionID = ""
		}
	}
	if ocSessionID == "" {
		ocSess, err := client.CreateSession(ctx, fmt.Sprintf("%s · %s", sess.ServerIP, sess.Title), wsDir)
		if err != nil {
			emit(map[string]any{"type": "task_failed", "error": err.Error()})
			return agent.RunResult{Reply: "创建 OpenCode 隔离会话失败：" + err.Error()}
		}
		ocSessionID = ocSess.ID
		sess.OpenCodeSessionID = ocSessionID
		_ = r.store.UpdateServerSessionOpenCodeID(sess.ID, ocSessionID)
	}

	// 4. Bind the active run into our MCP Gateway (immutable user + server + approvalMode)
	bound := &BoundRun{
		SessionDBID:  sess.ID,
		UserID:       sess.UserID,
		ServerIP:     sess.ServerIP,
		WorkspaceDir: wsDir,
		ApprovalMode: store.NormalizeApprovalMode(in.ApprovalMode),
		Target:       in.Target,
		Emit:         emit,
	}
	r.mcp.BindRun(ocSessionID, bound)
	defer r.mcp.UnbindRun(ocSessionID)

	promptText := in.Query
	if strings.TrimSpace(in.ApprovedCommand) != "" {
		emit(map[string]any{
			"type":    "ops_progress",
			"stage":   "cmd_exec_start",
			"message": "已通过一次性审批，正在执行：" + in.ApprovedCommand,
		})
		var sshRes sshclient.Result
		var sshErr error
		if in.ApprovedSudo {
			sshRes, sshErr = sshclient.ExecSudo(ctx, in.Target, in.ApprovedCommand)
		} else {
			sshRes, sshErr = sshclient.Exec(ctx, in.Target, in.ApprovedCommand)
		}
		bound.MarkExecuted()
		out := sshRes.Output
		if sshErr != nil {
			out = "执行失败: " + sshErr.Error()
		} else if out == "" {
			out = fmt.Sprintf("(exitCode=%d，无标准输出)", sshRes.ExitCode)
		}
		emit(map[string]any{
			"type":    "ops_progress",
			"stage":   "cmd_exec_done",
			"message": fmt.Sprintf("审批命令执行完成 (exitCode=%d)", sshRes.ExitCode),
		})
		promptText = fmt.Sprintf("用户已批准并执行了命令 `%s`（exitCode=%d），输出如下：\n```\n%s\n```\n请基于以上结果继续完成排查或给出最终总结。", in.ApprovedCommand, sshRes.ExitCode, clipMCPText(out, 6000))
	}

	emit(map[string]any{"type": "status", "status": "RUNNING"})
	userMsgID, err := client.SendPrompt(ctx, ocSessionID, wsDir, promptText)
	if err != nil {
		emit(map[string]any{"type": "task_failed", "error": err.Error()})
		return agent.RunResult{Reply: "发送 OpenCode 任务失败：" + err.Error()}
	}

	// 5. Poll until turn finishes (idle message after userMsgID), pauses for approval, or is stopped
	ticker := time.NewTicker(600 * time.Millisecond)
	defer ticker.Stop()
	deadline := time.Now().Add(4 * time.Minute)

	for {
		select {
		case <-ctx.Done():
			intCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			_ = client.Interrupt(intCtx, ocSessionID, wsDir)
			cancel()
			emit(map[string]any{"type": "ops_progress", "stage": "agent_stopped", "message": "已向 OpenCode 发送中断信号。"})
			return agent.RunResult{
				Reply:    "OpenCode 任务已强制中断。",
				Executed: bound.ExecutedAny(),
				Stopped:  true,
			}

		case <-ticker.C:
			// Check if an MCP tool raised a one-time approval pause
			if appr := bound.PendingApproval(); appr != nil {
				intCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				_ = client.Interrupt(intCtx, ocSessionID, wsDir)
				cancel()
				emit(map[string]any{"type": "status", "status": "PAUSED"})
				return agent.RunResult{
					Reply:           fmt.Sprintf("需要人工确认（风险等级：%s，%s）：`%s`", appr.RiskLevel, appr.Reason, appr.Command),
					Executed:        bound.ExecutedAny(),
					NeedRiskConfirm: true,
					ApprovalID:      appr.ID,
					RiskCommand:     appr.Command,
					RiskLevel:       appr.RiskLevel,
					RiskReason:      appr.Reason,
				}
			}

			// Defense-in-depth: reject any unexpected local host tool permission prompt
			if perms, err := client.ListPendingPermissions(ctx, ocSessionID, wsDir); err == nil {
				for _, p := range perms {
					_ = client.RejectPermission(ctx, ocSessionID, p.ID, wsDir)
				}
			}

			if time.Now().After(deadline) {
				intCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				_ = client.Interrupt(intCtx, ocSessionID, wsDir)
				cancel()
				return agent.RunResult{
					Reply:    "OpenCode 执行超过单轮时限，已暂停。",
					Executed: bound.ExecutedAny(),
					Timeout:  true,
				}
			}

			msgs, err := client.ListMessages(ctx, ocSessionID, wsDir)
			if err != nil {
				continue
			}

			done, reply := extractTurnOutcome(msgs, userMsgID)
			if done {
				if appr := bound.PendingApproval(); appr != nil {
					emit(map[string]any{"type": "status", "status": "PAUSED"})
					return agent.RunResult{
						Reply:           fmt.Sprintf("需要人工确认（风险等级：%s，%s）：`%s`", appr.RiskLevel, appr.Reason, appr.Command),
						Executed:        bound.ExecutedAny(),
						NeedRiskConfirm: true,
						ApprovalID:      appr.ID,
						RiskCommand:     appr.Command,
						RiskLevel:       appr.RiskLevel,
						RiskReason:      appr.Reason,
					}
				}
				if reply == "" {
					reply = "OpenCode 巡检任务已完成。"
				}
				emit(map[string]any{"type": "task_done", "summary": reply})
				return agent.RunResult{
					Reply:    reply,
					Executed: bound.ExecutedAny(),
				}
			}
		}
	}
}

// extractTurnOutcome inspects newest-first OpenCode messages back to userMsgID.
func extractTurnOutcome(msgs []OCMessage, userMsgID string) (bool, string) {
	if len(msgs) == 0 {
		return false, ""
	}
	var turnMsgs []OCMessage
	foundUser := false
	for _, m := range msgs {
		if m.ID == userMsgID {
			foundUser = true
			break
		}
		turnMsgs = append(turnMsgs, m)
	}
	if !foundUser || len(turnMsgs) == 0 {
		return false, ""
	}

	hasIdle := false
	var latestAssistantText string
	for _, m := range turnMsgs {
		if m.Type == "idle" {
			hasIdle = true
		}
		if m.Type == "assistant" && latestAssistantText == "" {
			var parts []string
			for _, p := range m.Content {
				if p.Type == "text" && strings.TrimSpace(p.Text) != "" {
					parts = append(parts, strings.TrimSpace(p.Text))
				}
			}
			if len(parts) > 0 {
				latestAssistantText = strings.Join(parts, "\n\n")
			}
		}
	}
	return hasIdle, latestAssistantText
}
