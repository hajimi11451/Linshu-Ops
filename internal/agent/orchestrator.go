package agent

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/hajimi11451/Linshu-Ops/internal/diagnosis"
	"github.com/hajimi11451/Linshu-Ops/internal/llm"
	"github.com/hajimi11451/Linshu-Ops/internal/monitor"
	"github.com/hajimi11451/Linshu-Ops/internal/sshclient"
	"github.com/hajimi11451/Linshu-Ops/internal/store"
	"github.com/hajimi11451/Linshu-Ops/internal/workspace"
)

// EventSink pushes real-time agent lifecycle events to WebSocket clients.
type EventSink func(payload map[string]any)

// RunRequest configures one AgentLoop execution against a remote server.
type RunRequest struct {
	Query        string
	Target       sshclient.Target
	MaxRounds    int
	ApprovalMode string // "manual" | "auto"
	AllowRisk    bool   // true when resuming after explicit user approval
	RiskCommand  string
	RiskSudo     bool
	Messages     []llm.Message // optional continuation history
	SessionDBID  int64
	UserID       int64
	WorkspaceDir string
	WorkspaceMgr *workspace.Manager
	Store        *store.Store
}

// RunResult captures the terminal or paused state of an AgentLoop execution.
type RunResult struct {
	Reply           string
	Executed        bool
	NeedRiskConfirm bool
	ApprovalID      string
	RiskCommand     string
	RiskLevel       string
	RiskReason      string
	Timeout         bool
	Stopped         bool
	Messages        []llm.Message
	ChartSuggest    bool
	ChartReason     string
	ChartTemplate   string
	ChartTitle      string
	ChartTimeRange  string
}

// Orchestrator implements a lean, safe, tool-calling ReAct ops agent powered by DeepSeek V4.1.
type Orchestrator struct {
	llm       *llm.Client
	monitor   *monitor.Service
	diagnosis *diagnosis.Service
}

func NewOrchestrator(llmClient *llm.Client, mon *monitor.Service, diag *diagnosis.Service) *Orchestrator {
	return &Orchestrator{
		llm:       llmClient,
		monitor:   mon,
		diagnosis: diag,
	}
}

func agentTools(withNotes bool) []map[string]any {
	tools := []map[string]any{
		{
			"type": "function",
			"function": map[string]any{
				"name":        "execute_command",
				"description": "在目标 Linux 服务器上通过 SSH 执行一条命令。只读排查命令自动执行；写操作与高危命令根据用户「人工判断/全部放行」策略决定是否需要审批。",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"command": map[string]any{
							"type":        "string",
							"description": "要执行的单条 Linux shell 命令",
						},
						"use_sudo": map[string]any{
							"type":        "boolean",
							"description": "是否需要 sudo 提权执行，默认 false",
						},
						"reason": map[string]any{
							"type":        "string",
							"description": "简短说明执行目的",
						},
					},
					"required": []string{"command"},
				},
			},
		},
		{
			"type": "function",
			"function": map[string]any{
				"name":        "read_log",
				"description": "读取目标服务器的项目或服务日志。支持普通文件路径（如 /var/log/nginx/error.log）、Docker 容器日志（docker:容器名）以及 systemd 日志（systemd:服务名）。",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"log_path": map[string]any{
							"type":        "string",
							"description": "日志路径，支持文件路径、docker:容器名 或 systemd:服务名",
						},
						"lines": map[string]any{
							"type":        "integer",
							"description": "读取末尾行数，默认 120，最大 400",
						},
						"keyword": map[string]any{
							"type":        "string",
							"description": "可选关键字过滤（正则或关键词，如 error|exception）",
						},
						"use_sudo": map[string]any{
							"type":        "boolean",
							"description": "是否使用 sudo 读取",
						},
					},
					"required": []string{"log_path"},
				},
			},
		},
		{
			"type": "function",
			"function": map[string]any{
				"name":        "get_server_metrics",
				"description": "获取目标服务器已采集的 CPU、内存、网络、磁盘监控数据与历史摘要。",
				"parameters": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"time_range": map[string]any{
							"type":        "string",
							"description": "时间范围：15m / 30m / 1h / 6h / 24h，默认 1h",
						},
					},
				},
			},
		},
	}

	if withNotes {
		tools = append(tools,
			map[string]any{
				"type": "function",
				"function": map[string]any{
					"name":        "list_notes",
					"description": "列出当前服务器专属隔离目录 notes/ 下的排障笔记文件列表。",
					"parameters":  map[string]any{"type": "object", "properties": map[string]any{}},
				},
			},
			map[string]any{
				"type": "function",
				"function": map[string]any{
					"name":        "read_note",
					"description": "读取当前服务器专属 notes/ 目录中的排障笔记。",
					"parameters": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"filename": map[string]any{"type": "string", "description": "笔记文件名"},
						},
						"required": []string{"filename"},
					},
				},
			},
			map[string]any{
				"type": "function",
				"function": map[string]any{
					"name":        "save_note",
					"description": "保存或更新当前服务器专属 notes/ 目录下的排障笔记（仅限本服务器隔离目录）。",
					"parameters": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"filename": map[string]any{"type": "string", "description": "笔记文件名"},
							"content":  map[string]any{"type": "string", "description": "Markdown 格式笔记内容"},
						},
						"required": []string{"filename", "content"},
					},
				},
			},
		)
	}
	return tools
}

// Run executes the lightweight ReAct tool-calling loop with real-time progress events.
func (o *Orchestrator) Run(ctx context.Context, req RunRequest, emit EventSink) RunResult {
	if emit == nil {
		emit = func(map[string]any) {}
	}
	maxRounds := req.MaxRounds
	if maxRounds <= 0 {
		maxRounds = 12
	}
	if maxRounds > 30 {
		maxRounds = 30
	}
	approvalMode := store.NormalizeApprovalMode(req.ApprovalMode)
	withNotes := req.WorkspaceMgr != nil && req.WorkspaceDir != ""

	messages := req.Messages
	if len(messages) == 0 {
		sysPrompt := fmt.Sprintf(`你是灵枢智能运维 Agent（Linshu-Ops v2），当前处于独立隔离工作区，专门协助运维 Linux 服务器：%s（SSH 用户：%s）。
工作原则：
1. 始终先使用只读工具采集事实（指标、进程、端口、容器、日志），不要凭空猜测。
2. 工具调用尽量精简合并，避免无意义的重复命令。
3. 查看 Docker 项目日志用 read_log 传 docker:<容器名>；查看 systemd 服务日志传 systemd:<服务名>。
4. 如沉淀了本机配置路径或故障根因，可用 save_note 记录到本服务器专属 notes/ 目录。
5. 查清结论后，立即用结构化中文 Markdown 总结：现状结论、关键证据、根因判断与下一步建议。`,
			req.Target.Host, req.Target.Username)

		messages = []llm.Message{
			{Role: "system", Content: sysPrompt},
			{Role: "user", Content: req.Query},
		}
	}

	// If resuming after user confirmed an approved command, execute it first.
	if req.AllowRisk && strings.TrimSpace(req.RiskCommand) != "" {
		emit(map[string]any{
			"type":    "ops_progress",
			"stage":   "cmd_exec_start",
			"message": "用户已确认审批，正在执行：" + req.RiskCommand,
		})
		var res sshclient.Result
		var err error
		if req.RiskSudo {
			res, err = sshclient.ExecSudo(ctx, req.Target, req.RiskCommand)
		} else {
			res, err = sshclient.Exec(ctx, req.Target, req.RiskCommand)
		}
		out := res.Output
		if err != nil {
			out = "执行错误: " + err.Error()
		}
		if out == "" {
			out = fmt.Sprintf("(命令已退出，exitCode=%d，无标准输出)", res.ExitCode)
		}
		emit(map[string]any{
			"type":    "ops_progress",
			"stage":   "cmd_exec_done",
			"message": fmt.Sprintf("审批命令执行完成 (exitCode=%d)", res.ExitCode),
		})
		messages = append(messages, llm.Message{
			Role:    "user",
			Content: fmt.Sprintf("我已确认并执行命令 `%s`，退出码=%d，输出如下：\n%s\n请基于结果继续排查或给出最终总结。", req.RiskCommand, res.ExitCode, clipText(out, 6000)),
		})
	}

	emit(map[string]any{"type": "status", "status": "RUNNING"})
	tools := agentTools(withNotes)
	executedAny := req.AllowRisk

	for round := 1; round <= maxRounds; round++ {
		if ctx.Err() != nil {
			emit(map[string]any{"type": "ops_progress", "stage": "agent_stopped", "message": "任务已被用户中断。"})
			return RunResult{
				Reply:    "任务已强制中断。",
				Executed: executedAny,
				Stopped:  true,
				Messages: messages,
			}
		}

		emit(map[string]any{
			"type":    "ops_progress",
			"stage":   "agent_think",
			"message": fmt.Sprintf("第 %d/%d 轮推理分析中...", round, maxRounds),
		})

		msg, err := o.llm.Complete(ctx, o.llm.AgentModelName(), messages, tools, false)
		if err != nil {
			if errors.Is(err, context.Canceled) || ctx.Err() != nil {
				return RunResult{Reply: "任务已强制中断。", Executed: executedAny, Stopped: true, Messages: messages}
			}
			emit(map[string]any{"type": "task_failed", "error": err.Error()})
			return RunResult{
				Reply:    "AI 推理调用失败：" + err.Error(),
				Executed: executedAny,
				Messages: messages,
			}
		}

		messages = append(messages, msg)

		if len(msg.ToolCalls) == 0 {
			reply := strings.TrimSpace(msg.Content)
			if reply == "" {
				reply = "巡检分析已完成。"
			}
			emit(map[string]any{"type": "task_done", "summary": reply})
			res := RunResult{
				Reply:    reply,
				Executed: executedAny,
				Messages: messages,
			}
			suggestChartIfHelpful(req.Query, &res)
			return res
		}

		for _, tc := range msg.ToolCalls {
			if ctx.Err() != nil {
				return RunResult{Reply: "任务已强制中断。", Executed: executedAny, Stopped: true, Messages: messages}
			}
			var args map[string]any
			_ = json.Unmarshal([]byte(tc.Function.Arguments), &args)
			if args == nil {
				args = map[string]any{}
			}

			switch tc.Function.Name {
			case "execute_command":
				cmdStr := strings.TrimSpace(fmt.Sprint(args["command"]))
				useSudo, _ := args["use_sudo"].(bool)
				reason := ""
				if v, ok := args["reason"]; ok && v != nil {
					reason = strings.TrimSpace(fmt.Sprint(v))
				}
				risk := AssessCommand(cmdStr)
				needsApproval := risk.IsHighRisk || (risk.RiskLevel == "中" && approvalMode != store.ApprovalAuto)
				if needsApproval {
					apprReason := risk.Reason
					if reason != "" {
						apprReason = fmt.Sprintf("%s（%s）", apprReason, reason)
					}
					apprID := ""
					if req.Store != nil {
						apprID = "apr_" + randHex(8)
						_ = req.Store.CreateApproval(&store.Approval{
							ID:        apprID,
							SessionID: req.SessionDBID,
							UserID:    req.UserID,
							ServerIP:  req.Target.Host,
							Command:   cmdStr,
							UseSudo:   useSudo,
							RiskLevel: risk.RiskLevel,
							Reason:    apprReason,
							Status:    store.ApprovalStatusPending,
							ExpiresAt: time.Now().Add(15 * time.Minute),
						})
					}
					emit(map[string]any{"type": "status", "status": "PAUSED"})
					return RunResult{
						Reply:           fmt.Sprintf("需要人工确认（风险等级：%s，%s）：`%s`", risk.RiskLevel, apprReason, cmdStr),
						Executed:        executedAny,
						NeedRiskConfirm: true,
						ApprovalID:      apprID,
						RiskCommand:     cmdStr,
						RiskLevel:       risk.RiskLevel,
						RiskReason:      apprReason,
						Messages:        messages[:len(messages)-1],
					}
				}

				emit(map[string]any{
					"type":    "ops_progress",
					"stage":   "cmd_exec_start",
					"message": "执行命令：" + cmdStr,
				})
				var sshRes sshclient.Result
				var sshErr error
				if useSudo {
					sshRes, sshErr = sshclient.ExecSudo(ctx, req.Target, cmdStr)
				} else {
					sshRes, sshErr = sshclient.Exec(ctx, req.Target, cmdStr)
				}
				executedAny = true
				toolOut := sshRes.Output
				if sshErr != nil {
					toolOut = "SSH 错误: " + sshErr.Error()
					emit(map[string]any{"type": "ops_progress", "stage": "cmd_exec_fail", "message": "命令执行失败：" + sshErr.Error()})
				} else {
					if toolOut == "" {
						toolOut = fmt.Sprintf("(退出码=%d，无输出)", sshRes.ExitCode)
					} else {
						toolOut = fmt.Sprintf("(exitCode=%d)\n%s", sshRes.ExitCode, toolOut)
					}
					emit(map[string]any{"type": "ops_progress", "stage": "cmd_exec_done", "message": fmt.Sprintf("命令完成 (exitCode=%d)", sshRes.ExitCode)})
				}
				toolOut = clipText(toolOut, 8000)
				emit(map[string]any{"type": "tool_call", "tool": "execute_command", "args": args, "result": toolOut})
				messages = append(messages, llm.Message{
					Role:       "tool",
					ToolCallID: tc.ID,
					Name:       tc.Function.Name,
					Content:    toolOut,
				})

			case "read_log":
				logPath := strings.TrimSpace(fmt.Sprint(args["log_path"]))
				keyword := ""
				if v, ok := args["keyword"]; ok && v != nil {
					keyword = strings.TrimSpace(fmt.Sprint(v))
				}
				lines := 120
				if v, ok := args["lines"].(float64); ok && v > 0 {
					lines = int(v)
				}
				useSudo, _ := args["use_sudo"].(bool)

				emit(map[string]any{"type": "ops_progress", "stage": "log_read_start", "message": "读取日志：" + logPath})
				logText, err := o.diagnosis.FetchLog(ctx, req.Target, logPath, useSudo, lines, keyword)
				executedAny = true
				if err != nil {
					logText = "读取日志失败: " + err.Error()
				} else if logText == "" {
					logText = "(日志为空或无匹配行)"
				}
				logText = clipText(logText, 8000)
				emit(map[string]any{"type": "ops_progress", "stage": "log_read_done", "message": "日志读取完成：" + logPath})
				emit(map[string]any{"type": "tool_call", "tool": "read_log", "args": args, "result": logText})
				messages = append(messages, llm.Message{
					Role:       "tool",
					ToolCallID: tc.ID,
					Name:       tc.Function.Name,
					Content:    logText,
				})

			case "get_server_metrics":
				tr := "1h"
				if v, ok := args["time_range"]; ok && v != nil && strings.TrimSpace(fmt.Sprint(v)) != "" {
					tr = strings.TrimSpace(fmt.Sprint(v))
				}
				emit(map[string]any{"type": "ops_progress", "stage": "metrics_fetch_start", "message": "获取服务器监控指标..."})
				summary := o.monitor.GetMetricsSummary(req.Target.Host, tr)
				b, _ := json.Marshal(summary)
				toolOut := clipText(string(b), 6000)
				emit(map[string]any{"type": "ops_progress", "stage": "metrics_fetch_done", "message": "监控数据已获取"})
				emit(map[string]any{"type": "tool_call", "tool": "get_server_metrics", "args": args, "result": toolOut})
				messages = append(messages, llm.Message{
					Role:       "tool",
					ToolCallID: tc.ID,
					Name:       tc.Function.Name,
					Content:    toolOut,
				})

			case "list_notes":
				var toolOut string
				if withNotes {
					notes, err := req.WorkspaceMgr.ListNotes(req.WorkspaceDir)
					if err != nil {
						toolOut = "读取失败: " + err.Error()
					} else {
						b, _ := json.Marshal(notes)
						toolOut = string(b)
					}
				} else {
					toolOut = "[]"
				}
				messages = append(messages, llm.Message{Role: "tool", ToolCallID: tc.ID, Name: tc.Function.Name, Content: toolOut})

			case "read_note":
				fn := strings.TrimSpace(fmt.Sprint(args["filename"]))
				var toolOut string
				if withNotes {
					note, err := req.WorkspaceMgr.ReadNote(req.WorkspaceDir, fn)
					if err != nil {
						toolOut = "读取笔记失败: " + err.Error()
					} else {
						toolOut = clipText(note.Content, 8000)
					}
				} else {
					toolOut = "工作区未初始化"
				}
				messages = append(messages, llm.Message{Role: "tool", ToolCallID: tc.ID, Name: tc.Function.Name, Content: toolOut})

			case "save_note":
				fn := strings.TrimSpace(fmt.Sprint(args["filename"]))
				content := fmt.Sprint(args["content"])
				var toolOut string
				if withNotes {
					note, err := req.WorkspaceMgr.SaveNote(req.WorkspaceDir, fn, content)
					if err != nil {
						toolOut = "保存笔记失败: " + err.Error()
					} else {
						toolOut = fmt.Sprintf("已保存到本服务器专属笔记：notes/%s", note.Name)
						emit(map[string]any{"type": "ops_progress", "stage": "cmd_exec_done", "message": toolOut})
					}
				} else {
					toolOut = "工作区未初始化"
				}
				messages = append(messages, llm.Message{Role: "tool", ToolCallID: tc.ID, Name: tc.Function.Name, Content: toolOut})

			default:
				messages = append(messages, llm.Message{
					Role:       "tool",
					ToolCallID: tc.ID,
					Name:       tc.Function.Name,
					Content:    "未知工具: " + tc.Function.Name,
				})
			}
		}
	}

	emit(map[string]any{
		"type":    "ops_progress",
		"stage":   "agent_timeout",
		"message": fmt.Sprintf("已达到最大轮次 (%d)，任务已暂停，你可以点击「继续执行」。", maxRounds),
	})
	return RunResult{
		Reply:    fmt.Sprintf("已执行 %d 轮排查，尚未完全结束。你可以点击「继续执行」让灵枢接着排查。", maxRounds),
		Executed: executedAny,
		Timeout:  true,
		Messages: messages,
	}
}

func suggestChartIfHelpful(query string, res *RunResult) {
	q := strings.ToLower(query)
	if strings.Contains(q, "cpu") || strings.Contains(q, "内存") || strings.Contains(q, "负载") || strings.Contains(q, "状态") || strings.Contains(q, "监控") {
		res.ChartSuggest = true
		res.ChartReason = "结合服务器近期 CPU 与内存趋势图，可以更直观判断资源波动。"
		res.ChartTemplate = "cpu_mem_trend"
		res.ChartTitle = "CPU / 内存趋势图"
		res.ChartTimeRange = "1h"
	}
}

func clipText(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[len(r)-maxRunes:]) + "\n...(已截断，仅保留末尾部分)"
}

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
