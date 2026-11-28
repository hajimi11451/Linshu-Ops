package opencode

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/hajimi11451/Linshu-Ops/internal/agent"
	"github.com/hajimi11451/Linshu-Ops/internal/diagnosis"
	"github.com/hajimi11451/Linshu-Ops/internal/monitor"
	"github.com/hajimi11451/Linshu-Ops/internal/sshclient"
	"github.com/hajimi11451/Linshu-Ops/internal/store"
	"github.com/hajimi11451/Linshu-Ops/internal/workspace"
)

// BoundRun connects a trusted OpenCode runtime sessionID to one immutable user+server context.
type BoundRun struct {
	SessionDBID  int64
	UserID       int64
	ServerIP     string
	WorkspaceDir string
	ApprovalMode string // "manual" | "auto"
	Target       sshclient.Target
	Emit         agent.EventSink

	mu              sync.Mutex
	pendingApproval *store.Approval
	executedAny     bool
}

func (b *BoundRun) SetPendingApproval(a *store.Approval) {
	b.mu.Lock()
	b.pendingApproval = a
	b.mu.Unlock()
}

func (b *BoundRun) PendingApproval() *store.Approval {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.pendingApproval
}

func (b *BoundRun) MarkExecuted() {
	b.mu.Lock()
	b.executedAny = true
	b.mu.Unlock()
}

func (b *BoundRun) ExecutedAny() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.executedAny
}

// MCPGateway serves Streamable-HTTP JSON-RPC 2.0 MCP tools strictly over 127.0.0.1.
// The LLM has ZERO ability to specify server IP or credentials; the gateway resolves
// the bound server exclusively from OpenCode's trusted _meta["ai.opencode/sessionID"].
type MCPGateway struct {
	token     string
	store     *store.Store
	monitor   *monitor.Service
	diagnosis *diagnosis.Service
	workspace *workspace.Manager

	mu         sync.RWMutex
	activeRuns map[string]*BoundRun // ocSessionID -> BoundRun
}

func NewMCPGateway(token string, st *store.Store, mon *monitor.Service, diag *diagnosis.Service, ws *workspace.Manager) *MCPGateway {
	return &MCPGateway{
		token:      token,
		store:      st,
		monitor:    mon,
		diagnosis:  diag,
		workspace:  ws,
		activeRuns: make(map[string]*BoundRun),
	}
}

func (g *MCPGateway) BindRun(ocSessionID string, run *BoundRun) {
	g.mu.Lock()
	g.activeRuns[ocSessionID] = run
	g.mu.Unlock()
}

func (g *MCPGateway) UnbindRun(ocSessionID string) {
	g.mu.Lock()
	delete(g.activeRuns, ocSessionID)
	g.mu.Unlock()
}

func (g *MCPGateway) getRun(ocSessionID string) *BoundRun {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.activeRuns[ocSessionID]
}

type jsonRPCReq struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

func (g *MCPGateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Enforce loopback-only + per-boot Bearer token
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	if host != "" && host != "127.0.0.1" && host != "::1" {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+g.token {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	defer r.Body.Close()
	var req jsonRPCReq
	if err := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1024*1024)).Decode(&req); err != nil {
		writeRPCError(w, nil, -32700, "invalid JSON")
		return
	}

	switch req.Method {
	case "initialize":
		writeRPCResult(w, req.ID, map[string]any{
			"protocolVersion": "2025-11-25",
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "linshu-ops", "version": "2.1.0"},
		})

	case "notifications/initialized", "notifications/cancelled":
		w.WriteHeader(http.StatusAccepted)

	case "tools/list":
		writeRPCResult(w, req.ID, map[string]any{"tools": mcpToolDefinitions()})

	case "tools/call":
		var params struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
			Meta      map[string]any `json:"_meta"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil {
			writeRPCError(w, req.ID, -32602, "invalid tool call params")
			return
		}
		ocSessionID := ""
		if params.Meta != nil {
			if v, ok := params.Meta["ai.opencode/sessionID"]; ok && v != nil {
				ocSessionID = strings.TrimSpace(fmt.Sprint(v))
			}
		}
		text, isErr := g.dispatchTool(r.Context(), ocSessionID, params.Name, params.Arguments)
		writeRPCResult(w, req.ID, map[string]any{
			"content": []map[string]any{{"type": "text", "text": text}},
			"isError": isErr,
		})

	default:
		writeRPCResult(w, req.ID, map[string]any{})
	}
}

func (g *MCPGateway) dispatchTool(ctx context.Context, ocSessionID, name string, args map[string]any) (string, bool) {
	run := g.getRun(ocSessionID)
	if run == nil {
		return "错误：未找到与当前会话绑定的活动服务器上下文，拒绝执行跨会话工具调用。", true
	}
	if args == nil {
		args = map[string]any{}
	}
	emit := run.Emit
	if emit == nil {
		emit = func(map[string]any) {}
	}

	switch name {
	case "linshu_get_metrics":
		tr := strArg(args, "time_range")
		if tr == "" {
			tr = "1h"
		}
		emit(map[string]any{"type": "ops_progress", "stage": "metrics_fetch_start", "message": "获取本机监控指标 (" + run.ServerIP + ")..."})
		summary := g.monitor.GetMetricsSummary(run.ServerIP, tr)
		b, _ := json.Marshal(summary)
		out := clipMCPText(string(b), 6000)
		emit(map[string]any{"type": "ops_progress", "stage": "metrics_fetch_done", "message": "监控数据已获取"})
		emit(map[string]any{"type": "tool_call", "tool": name, "args": args, "result": out})
		return out, false

	case "linshu_read_log":
		logPath := strArg(args, "log_path")
		keyword := strArg(args, "keyword")
		lines := intArg(args, "lines", 150)
		useSudo := boolArg(args, "use_sudo")
		emit(map[string]any{"type": "ops_progress", "stage": "log_read_start", "message": "读取日志：" + logPath})
		content, err := g.diagnosis.FetchLog(ctx, run.Target, logPath, useSudo, lines, keyword)
		run.MarkExecuted()
		if err != nil {
			return "读取日志失败: " + err.Error(), true
		}
		if content == "" {
			content = "(日志为空或无匹配内容)"
		}
		out := clipMCPText(content, 8000)
		emit(map[string]any{"type": "ops_progress", "stage": "log_read_done", "message": "日志读取完成：" + logPath})
		emit(map[string]any{"type": "tool_call", "tool": name, "args": args, "result": out})
		return out, false

	case "linshu_exec":
		cmdStr := strArg(args, "command")
		useSudo := boolArg(args, "use_sudo")
		reason := strArg(args, "reason")
		if cmdStr == "" {
			return "command 不能为空", true
		}

		risk := agent.AssessCommand(cmdStr)
		// Policy enforcement:
		// - "高" (catastrophic): ALWAYS require explicit one-time user approval.
		// - "中" (state-changing): require approval in "manual" mode; auto-execute in "auto" mode.
		// - "低" (read-only): always auto-execute.
		needsApproval := risk.IsHighRisk || (risk.RiskLevel == "中" && run.ApprovalMode != store.ApprovalAuto)
		if needsApproval {
			apprReason := risk.Reason
			if reason != "" {
				apprReason = fmt.Sprintf("%s（操作说明：%s）", apprReason, reason)
			}
			appr := &store.Approval{
				ID:        "apr_" + randomHex(8),
				SessionID: run.SessionDBID,
				UserID:    run.UserID,
				ServerIP:  run.ServerIP,
				Command:   cmdStr,
				UseSudo:   useSudo,
				RiskLevel: risk.RiskLevel,
				Reason:    apprReason,
				Status:    store.ApprovalStatusPending,
				ExpiresAt: time.Now().Add(15 * time.Minute),
			}
			_ = g.store.CreateApproval(appr)
			run.SetPendingApproval(appr)
			return fmt.Sprintf("APPROVAL_REQUIRED: 该命令风险等级为「%s」（%s），已暂停并等待用户在控制台确认执行（审批单号 %s）。请停止继续调用工具并向用户说明待确认命令。", risk.RiskLevel, apprReason, appr.ID), false
		}

		emit(map[string]any{"type": "ops_progress", "stage": "cmd_exec_start", "message": "执行命令：" + cmdStr})
		var res sshclient.Result
		var err error
		if useSudo {
			res, err = sshclient.ExecSudo(ctx, run.Target, cmdStr)
		} else {
			res, err = sshclient.Exec(ctx, run.Target, cmdStr)
		}
		run.MarkExecuted()
		if err != nil {
			emit(map[string]any{"type": "ops_progress", "stage": "cmd_exec_fail", "message": "命令执行失败：" + err.Error()})
			return "SSH 执行失败: " + err.Error(), true
		}
		out := res.Output
		if out == "" {
			out = fmt.Sprintf("(exitCode=%d，无标准输出)", res.ExitCode)
		} else {
			out = fmt.Sprintf("(exitCode=%d)\n%s", res.ExitCode, out)
		}
		out = clipMCPText(out, 8000)
		emit(map[string]any{"type": "ops_progress", "stage": "cmd_exec_done", "message": fmt.Sprintf("命令执行完成 (exitCode=%d)", res.ExitCode)})
		emit(map[string]any{"type": "tool_call", "tool": name, "args": args, "result": out})
		return out, false

	case "linshu_list_notes":
		notes, err := g.workspace.ListNotes(run.WorkspaceDir)
		if err != nil {
			return "读取笔记列表失败: " + err.Error(), true
		}
		b, _ := json.Marshal(notes)
		return string(b), false

	case "linshu_read_note":
		fn := strArg(args, "filename")
		note, err := g.workspace.ReadNote(run.WorkspaceDir, fn)
		if err != nil {
			return "读取笔记失败: " + err.Error(), true
		}
		return clipMCPText(note.Content, 8000), false

	case "linshu_save_note":
		fn := strArg(args, "filename")
		content := strArg(args, "content")
		note, err := g.workspace.SaveNote(run.WorkspaceDir, fn, content)
		if err != nil {
			return "保存笔记失败: " + err.Error(), true
		}
		emit(map[string]any{"type": "ops_progress", "stage": "cmd_exec_done", "message": "已保存本机排障笔记：notes/" + note.Name})
		return fmt.Sprintf("已保存到本服务器专属笔记目录：notes/%s (%d bytes)", note.Name, note.Size), false

	default:
		return "未知工具: " + name, true
	}
}

func mcpToolDefinitions() []map[string]any {
	return []map[string]any{
		{
			"name":        "linshu_get_metrics",
			"description": "获取当前绑定服务器的 CPU、内存、网络、磁盘监控数据与历史趋势摘要（无需传 IP，已由系统强绑定）。",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"time_range": map[string]any{"type": "string", "description": "时间范围：15m / 30m / 1h / 6h / 24h，默认 1h"},
				},
			},
		},
		{
			"name":        "linshu_read_log",
			"description": "读取当前绑定服务器的项目/服务日志。支持文件路径（如 /var/log/nginx/error.log）、Docker 容器（docker:容器名）、systemd 服务（systemd:服务名）。",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"log_path": map[string]any{"type": "string", "description": "日志路径：文件路径 / docker:容器名 / systemd:服务名"},
					"lines":    map[string]any{"type": "integer", "description": "读取末尾行数，默认 150，最大 500"},
					"keyword":  map[string]any{"type": "string", "description": "可选关键字/正则过滤（如 error|panic）"},
					"use_sudo": map[string]any{"type": "boolean", "description": "是否使用 sudo 读取"},
				},
				"required": []string{"log_path"},
			},
		},
		{
			"name":        "linshu_exec",
			"description": "在当前绑定服务器上通过 SSH 执行单条 Linux 命令。只读排查命令自动执行；涉及修改/重启等变更操作会根据用户「人工判断/全部放行」策略决定是否需要用户审批。",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"command":  map[string]any{"type": "string", "description": "要执行的单条 Linux 命令"},
					"use_sudo": map[string]any{"type": "boolean", "description": "是否需要 sudo 提权执行"},
					"reason":   map[string]any{"type": "string", "description": "简短说明执行目的（用于变更审批展示）"},
				},
				"required": []string{"command"},
			},
		},
		{
			"name":        "linshu_list_notes",
			"description": "列出当前服务器专属隔离目录 notes/ 下的排障笔记文件列表。",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			"name":        "linshu_read_note",
			"description": "读取当前服务器专属 notes/ 目录中的指定排障笔记。",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"filename": map[string]any{"type": "string", "description": "笔记文件名（如 nginx-troubleshooting.md）"},
				},
				"required": []string{"filename"},
			},
		},
		{
			"name":        "linshu_save_note",
			"description": "保存或更新当前服务器专属 notes/ 目录下的排障笔记（仅限本服务器目录，用于沉淀本机服务路径、故障根因和经验）。",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"filename": map[string]any{"type": "string", "description": "笔记文件名（自动补 .md，禁止路径穿越）"},
					"content":  map[string]any{"type": "string", "description": "Markdown 格式的笔记正文"},
				},
				"required": []string{"filename", "content"},
			},
		},
	}
}

func writeRPCResult(w http.ResponseWriter, id any, result any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"result":  result,
	})
}

func writeRPCError(w http.ResponseWriter, id any, code int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"error":   map[string]any{"code": code, "message": msg},
	})
}

func strArg(m map[string]any, k string) string {
	v, ok := m[k]
	if !ok || v == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(v))
}

func intArg(m map[string]any, k string, def int) int {
	v, ok := m[k]
	if !ok || v == nil {
		return def
	}
	switch x := v.(type) {
	case float64:
		if int(x) > 0 {
			return int(x)
		}
	case int:
		if x > 0 {
			return x
		}
	}
	return def
}

func boolArg(m map[string]any, k string) bool {
	b, _ := m[k].(bool)
	return b
}

func clipMCPText(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[len(r)-maxRunes:]) + "\n...(已截断)"
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
