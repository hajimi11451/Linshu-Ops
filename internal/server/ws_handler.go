package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/hajimi11451/Linshu-Ops/internal/agent"
	"github.com/hajimi11451/Linshu-Ops/internal/llm"
	"github.com/hajimi11451/Linshu-Ops/internal/monitor"
	"github.com/hajimi11451/Linshu-Ops/internal/sshclient"
	"github.com/hajimi11451/Linshu-Ops/internal/store"
)

var wsUpgrader = websocket.Upgrader{
	ReadBufferSize:  4096,
	WriteBufferSize: 4096,
	CheckOrigin:     func(r *http.Request) bool { return true },
}

type wsSession struct {
	conn        *websocket.Conn
	user        *AuthUser
	writeMu     sync.Mutex
	stateMu     sync.Mutex
	cancelTask  context.CancelFunc
	lastTarget  sshclient.Target
	lastQuery   string
	lastMsgs    []llm.Message
	pendingRisk string
}

func (ws *wsSession) sendJSON(v any) {
	ws.writeMu.Lock()
	defer ws.writeMu.Unlock()
	_ = ws.conn.SetWriteDeadline(time.Now().Add(15 * time.Second))
	if err := ws.conn.WriteJSON(v); err != nil {
		slog.Debug("ws write failed", "err", err)
	}
}

func (ws *wsSession) emitEvent(payload map[string]any) {
	ws.sendJSON(payload)
}

func (ws *wsSession) stopRunning() bool {
	ws.stateMu.Lock()
	defer ws.stateMu.Unlock()
	if ws.cancelTask != nil {
		ws.cancelTask()
		ws.cancelTask = nil
		return true
	}
	return false
}

func (s *Server) handleOpsWebSocket(w http.ResponseWriter, r *http.Request) {
	au := s.extractAuthUser(r)
	if au == nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	conn, err := wsUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()

	sess := &wsSession{conn: conn, user: au}
	defer sess.stopRunning()

	sess.sendJSON(map[string]any{
		"type":    "welcome",
		"message": fmt.Sprintf("欢迎使用灵枢智能运维助手 v2（当前模型：%s）。选择已保存服务器即可开始实时排查与日志分析。", s.llm.ModelName()),
	})

	for {
		_, raw, err := conn.ReadMessage()
		if err != nil {
			return
		}
		text := strings.TrimSpace(string(raw))
		if strings.EqualFold(text, "ping") {
			sess.sendJSON(map[string]any{"type": "pong"})
			continue
		}

		var req map[string]any
		if err := json.Unmarshal(raw, &req); err != nil {
			sess.sendJSON(map[string]any{"type": "error", "message": "无效的 JSON 消息"})
			continue
		}

		msgType := strings.TrimSpace(fmt.Sprint(req["type"]))
		switch msgType {
		case "ops_force_stop":
			stopped := sess.stopRunning()
			sess.sendJSON(map[string]any{
				"type":    "ops_force_stop_result",
				"stopped": stopped,
				"message": "已中断当前正在执行的任务。",
			})

		case "chart_data_request":
			go s.handleWSChartData(sess, req)

		case "risk_execute":
			go s.handleWSRiskExecute(sess, req)

		case "ops_chat":
			go s.handleWSOpsChat(sess, req)

		default:
			sess.sendJSON(map[string]any{"type": "error", "message": "不支持的消息类型: " + msgType})
		}
	}
}

func (s *Server) handleWSOpsChat(sess *wsSession, req map[string]any) {
	sess.stopRunning()
	ctx, cancel := context.WithCancel(context.Background())
	sess.stateMu.Lock()
	sess.cancelTask = cancel
	sess.stateMu.Unlock()
	defer func() {
		cancel()
		sess.stateMu.Lock()
		sess.cancelTask = nil
		sess.stateMu.Unlock()
	}()

	query := strings.TrimSpace(strField(req, "query"))
	executeReq, _ := req["execute"].(bool)
	continueRun, _ := req["continueTask"].(bool)
	maxRounds := int(parseAnyInt64(req["maxRounds"]))
	if maxRounds <= 0 {
		maxRounds = 12
	}

	serverIP := strField(req, "serverIp")
	username := strField(req, "username")
	password := strField(req, "password")
	privateKey := strField(req, "privateKey")
	target := s.resolveSSHTarget(sess.user.UserID, serverIP, username, password, privateKey)

	if continueRun {
		sess.stateMu.Lock()
		prevMsgs := sess.lastMsgs
		prevTarget := sess.lastTarget
		prevQuery := sess.lastQuery
		sess.stateMu.Unlock()
		if len(prevMsgs) == 0 {
			sess.sendJSON(map[string]any{
				"type":  "ops_chat_result",
				"reply": "当前会话没有可继续的暂停任务，请重新发送需求。",
			})
			return
		}
		if target.Host == "" {
			target = prevTarget
		}
		res := s.agent.Run(ctx, agent.RunRequest{
			Query:     prevQuery,
			Target:    target,
			MaxRounds: maxRounds,
			Messages:  prevMsgs,
		}, sess.emitEvent)
		s.finalizeAgentResult(sess, prevQuery, target, res)
		return
	}

	if query == "" {
		sess.sendJSON(map[string]any{"type": "ops_chat_result", "reply": "请输入你的运维问题或巡检指令。"})
		return
	}

	canExec := executeReq && target.Host != "" && target.Username != "" && (target.Password != "" || target.PrivateKey != "")
	if canExec {
		sess.sendJSON(map[string]any{"type": "ops_progress", "stage": "intent_detecting", "message": "正在识别请求意图..."})
		intent := s.llm.ClassifyIntent(ctx, query)
		sess.sendJSON(map[string]any{"type": "ops_progress", "stage": "intent_result", "message": "意图识别：" + intent})
		if intent == "chat" {
			canExec = false
		}
	}

	if !canExec {
		answer, err := s.llm.Chat(ctx, query)
		if err != nil {
			answer = "AI 回复失败：" + err.Error()
		}
		sess.sendJSON(map[string]any{
			"type":     "ops_chat_result",
			"chatOnly": true,
			"executed": false,
			"query":    query,
			"reply":    answer,
		})
		return
	}

	res := s.agent.Run(ctx, agent.RunRequest{
		Query:     query,
		Target:    target,
		MaxRounds: maxRounds,
	}, sess.emitEvent)
	s.finalizeAgentResult(sess, query, target, res)
}

func (s *Server) handleWSRiskExecute(sess *wsSession, req map[string]any) {
	sess.stopRunning()
	ctx, cancel := context.WithCancel(context.Background())
	sess.stateMu.Lock()
	sess.cancelTask = cancel
	prevMsgs := sess.lastMsgs
	prevTarget := sess.lastTarget
	prevQuery := sess.lastQuery
	pendingCmd := sess.pendingRisk
	sess.pendingRisk = ""
	sess.stateMu.Unlock()
	defer func() {
		cancel()
		sess.stateMu.Lock()
		sess.cancelTask = nil
		sess.stateMu.Unlock()
	}()

	cmdStr := strings.TrimSpace(strField(req, "command"))
	if cmdStr == "" {
		cmdStr = pendingCmd
	}
	if cmdStr == "" || prevTarget.Host == "" {
		sess.sendJSON(map[string]any{
			"type":  "ops_chat_result",
			"reply": "未找到待确认的高风险命令上下文，请重新发起任务。",
		})
		return
	}

	res := s.agent.Run(ctx, agent.RunRequest{
		Query:       prevQuery,
		Target:      prevTarget,
		MaxRounds:   10,
		AllowRisk:   true,
		RiskCommand: cmdStr,
		Messages:    prevMsgs,
	}, sess.emitEvent)
	s.finalizeAgentResult(sess, prevQuery, prevTarget, res)
}

func (s *Server) finalizeAgentResult(sess *wsSession, query string, target sshclient.Target, res agent.RunResult) {
	sess.stateMu.Lock()
	sess.lastQuery = query
	sess.lastTarget = target
	sess.lastMsgs = res.Messages
	if res.NeedRiskConfirm {
		sess.pendingRisk = res.RiskCommand
	} else {
		sess.pendingRisk = ""
	}
	sess.stateMu.Unlock()

	sess.sendJSON(map[string]any{
		"type":            "ops_chat_result",
		"query":           query,
		"reply":           res.Reply,
		"executed":        res.Executed,
		"stopped":         res.Stopped,
		"timeout":         res.Timeout,
		"needRiskConfirm": res.NeedRiskConfirm,
		"riskCommand":     res.RiskCommand,
		"riskLevel":       res.RiskLevel,
		"chartSuggest":    res.ChartSuggest,
		"chartReason":     res.ChartReason,
		"chartTemplate":   res.ChartTemplate,
		"chartTitle":      res.ChartTitle,
		"chartTimeRange":  res.ChartTimeRange,
	})
}

func (s *Server) handleWSChartData(sess *wsSession, req map[string]any) {
	serverIP := sshclient.NormalizeServerIP(strField(req, "serverIp"))
	timeRange := strField(req, "timeRange")
	if timeRange == "" {
		timeRange = "1h"
	}
	template := strField(req, "chartTemplate")
	if template == "" {
		template = "cpu_mem_trend"
	}
	if serverIP == "" {
		sess.sendJSON(map[string]any{
			"type":    "chart_data_result",
			"success": false,
			"message": "缺少 serverIp，无法生成监控图表。",
		})
		return
	}

	summary := s.monitor.GetMetricsSummary(serverIP, timeRange)
	hist, _ := summary["history"].([]monitor.MetricPoint)
	current := s.monitor.GetRealtime(serverIP)
	health := monitor.BuildHealthState(s.store, sess.user.UserID, serverIP, current, hist)

	times := make([]string, 0, len(hist))
	cpus := make([]any, 0, len(hist))
	mems := make([]any, 0, len(hist))
	for _, pt := range hist {
		times = append(times, pt.Time)
		if pt.CPUUsage != nil {
			cpus = append(cpus, *pt.CPUUsage)
		} else {
			cpus = append(cpus, nil)
		}
		if pt.MemUsage != nil {
			mems = append(mems, *pt.MemUsage)
		} else {
			mems = append(mems, nil)
		}
	}

	var option map[string]any
	title := "CPU / 内存趋势图"
	switch template {
	case "anomaly_timeline":
		title = "异常时序图"
		infos, _ := s.store.QueryInfos(store.InfoFilter{UserID: sess.user.UserID, ServerIP: serverIP})
		counts := map[string]int{"高": 0, "中": 0, "低": 0}
		for _, item := range infos {
			lv := monitor.NormalizeRiskLevel(item.RiskLevel)
			if _, ok := counts[lv]; ok {
				counts[lv]++
			}
		}
		option = map[string]any{
			"tooltip": map[string]any{"trigger": "axis"},
			"xAxis":   map[string]any{"type": "category", "data": []string{"高风险", "中风险", "低风险"}},
			"yAxis":   map[string]any{"type": "value"},
			"series": []map[string]any{
				{"name": "告警数量", "type": "bar", "data": []int{counts["高"], counts["中"], counts["低"]}},
			},
		}
	case "health_score_radar":
		title = "健康评分雷达图"
		score, _ := health["score"].(int)
		cpuVal, _ := health["cpuUsage"].(float64)
		memVal, _ := health["memUsage"].(float64)
		option = map[string]any{
			"tooltip": map[string]any{},
			"radar": map[string]any{
				"indicator": []map[string]any{
					{"name": "综合健康", "max": 100},
					{"name": "CPU 裕度", "max": 100},
					{"name": "内存裕度", "max": 100},
				},
			},
			"series": []map[string]any{
				{
					"type": "radar",
					"data": []map[string]any{
						{"name": serverIP, "value": []float64{float64(score), 100 - cpuVal, 100 - memVal}},
					},
				},
			},
		}
	default:
		option = map[string]any{
			"tooltip": map[string]any{"trigger": "axis"},
			"legend":  map[string]any{"data": []string{"CPU (%)", "内存 (%)"}},
			"xAxis":   map[string]any{"type": "category", "data": times},
			"yAxis":   map[string]any{"type": "value", "min": 0, "max": 100},
			"series": []map[string]any{
				{"name": "CPU (%)", "type": "line", "smooth": true, "data": cpus},
				{"name": "内存 (%)", "type": "line", "smooth": true, "data": mems},
			},
		}
	}

	sess.sendJSON(map[string]any{
		"type":    "chart_data_result",
		"success": true,
		"chartData": map[string]any{
			"title":         fmt.Sprintf("%s · %s", serverIP, title),
			"serverIp":      serverIP,
			"timeRange":     timeRange,
			"chartTemplate": template,
			"option":        option,
			"healthState":   health,
		},
	})
}

func strField(m map[string]any, key string) string {
	v, ok := m[key]
	if !ok || v == nil {
		return ""
	}
	return strings.TrimSpace(fmt.Sprint(v))
}
