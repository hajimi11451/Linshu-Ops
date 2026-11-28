package server

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/hajimi11451/Linshu-Ops/internal/monitor"
	"github.com/hajimi11451/Linshu-Ops/internal/sshclient"
	"github.com/hajimi11451/Linshu-Ops/internal/store"
)

type extRPCReq struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// handleExternalMCP exposes a standard Streamable-HTTP read-only MCP endpoint (/mcp)
// so external AI assistants (Antigravity / 小小诺 / Claude / Cursor / AstrBot) can inspect
// server telemetry, alerts, project logs, DeepSeek diagnoses, and server notes without ever
// accessing SSH credentials or mutating servers.
func (s *Server) handleExternalMCP(w http.ResponseWriter, r *http.Request) {
	if s.cfg.ExternalMCPToken == "" {
		http.Error(w, `{"error":"external MCP disabled (set EXTERNAL_MCP_TOKEN in .env)"}`, http.StatusServiceUnavailable)
		return
	}

	if !s.verifyExternalMCPToken(r) {
		http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
		return
	}

	if r.Method == http.MethodDelete {
		w.WriteHeader(http.StatusOK)
		return
	}
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	defer r.Body.Close()
	var req extRPCReq
	if err := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1024*1024)).Decode(&req); err != nil {
		writeExtRPCError(w, nil, -32700, "invalid JSON")
		return
	}

	switch req.Method {
	case "initialize":
		proto := "2025-03-26"
		var initParams struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		if json.Unmarshal(req.Params, &initParams) == nil && initParams.ProtocolVersion != "" {
			proto = initParams.ProtocolVersion
		}
		writeExtRPCResult(w, req.ID, map[string]any{
			"protocolVersion": proto,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "linshu-ops-readonly", "version": s.version},
		})

	case "notifications/initialized", "notifications/cancelled":
		w.WriteHeader(http.StatusAccepted)

	case "ping":
		writeExtRPCResult(w, req.ID, map[string]any{})

	case "tools/list":
		writeExtRPCResult(w, req.ID, map[string]any{"tools": externalMCPToolDefs()})

	case "tools/call":
		var params struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil {
			writeExtRPCError(w, req.ID, -32602, "invalid params")
			return
		}
		user, err := s.resolveExternalMCPUser(r.URL.Query().Get("user"))
		if err != nil {
			writeExtRPCResult(w, req.ID, map[string]any{
				"content": []map[string]any{{"type": "text", "text": "错误: " + err.Error()}},
				"isError": true,
			})
			return
		}
		text, isErr := s.dispatchExternalMCPTool(r.Context(), user, params.Name, params.Arguments)
		writeExtRPCResult(w, req.ID, map[string]any{
			"content": []map[string]any{{"type": "text", "text": text}},
			"isError": isErr,
		})

	default:
		writeExtRPCResult(w, req.ID, map[string]any{})
	}
}

func (s *Server) verifyExternalMCPToken(r *http.Request) bool {
	expected := []byte(s.cfg.ExternalMCPToken)
	if len(expected) == 0 {
		return false
	}
	authz := strings.TrimSpace(r.Header.Get("Authorization"))
	if strings.HasPrefix(strings.ToLower(authz), "bearer ") {
		got := []byte(strings.TrimSpace(authz[7:]))
		if subtle.ConstantTimeCompare(got, expected) == 1 {
			return true
		}
	}
	if qTok := strings.TrimSpace(r.URL.Query().Get("token")); qTok != "" {
		if subtle.ConstantTimeCompare([]byte(qTok), expected) == 1 {
			return true
		}
	}
	return false
}

func (s *Server) resolveExternalMCPUser(overrideUsername string) (*store.User, error) {
	name := strings.TrimSpace(overrideUsername)
	if name == "" {
		name = strings.TrimSpace(s.cfg.ExternalMCPUser)
	}
	if name != "" {
		return s.store.GetUserByUsername(name)
	}
	users, err := s.store.ListUsers()
	if err != nil {
		return nil, err
	}
	if len(users) == 0 {
		return nil, fmt.Errorf("Linshu-Ops 尚无已注册用户，请先在控制台注册账号")
	}
	return users[0], nil
}

func (s *Server) resolveExternalServerIP(userID int64, raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if byAlias := s.store.FindServerIPByAlias(userID, trimmed); byAlias != "" {
		return sshclient.NormalizeServerIP(byAlias)
	}
	return sshclient.NormalizeServerIP(trimmed)
}

func (s *Server) dispatchExternalMCPTool(ctx context.Context, user *store.User, name string, args map[string]any) (string, bool) {
	if args == nil {
		args = map[string]any{}
	}

	switch name {
	case "linshu_overview":
		servers, enabledMap := s.monitor.GetMonitoredIPs(user.ID)
		aliases, _ := s.store.ListServerAliases(user.ID)
		logConfigs, _ := s.store.ListUserConfigsByKey(user.ID, store.ConfigKeyErrorLogPath)
		logCountByIP := map[string]int{}
		for _, c := range logConfigs {
			logCountByIP[sshclient.NormalizeServerIP(c.ServerIP)]++
		}

		items := make([]map[string]any, 0, len(servers))
		for _, ip := range servers {
			cur := s.monitor.GetRealtime(ip)
			hist := s.monitor.GetHistory(ip)
			health := monitor.BuildHealthState(s.store, user.ID, ip, cur, hist)
			notesCount := 0
			if s.workspace != nil {
				if notes, err := s.workspace.ListNotes(s.workspace.DirFor(user.ID, ip)); err == nil {
					notesCount = len(notes)
				}
			}
			items = append(items, map[string]any{
				"serverIp":         ip,
				"serverAlias":      aliases[ip],
				"monitorEnabled":   enabledMap[ip],
				"os":               cur["os"],
				"processor":        cur["processor"],
				"upTime":           cur["upTime"],
				"cpuUsage":         cur["cpuUsage"],
				"memUsage":         cur["memUsage"],
				"totalMemory":      cur["totalMemory"],
				"availableMemory":  cur["availableMemory"],
				"loadAvg":          cur["loadAvg"],
				"diskUsage":        cur["diskUsage"],
				"cpuTemp":          cur["cpuTemp"],
				"healthScore":      health["score"],
				"healthLabel":      health["label"],
				"healthLevel":      health["level"],
				"highRiskCount":    health["highRiskCount"],
				"activeAlertCount": health["activeAlertCount"],
				"logConfigsCount":  logCountByIP[ip],
				"notesCount":       notesCount,
			})
		}

		out := map[string]any{
			"user":        user.Username,
			"serverCount": len(items),
			"servers":     items,
		}
		if s.opencode != nil && s.opencode.Manager() != nil {
			out["opencode"] = s.opencode.Manager().Status()
		}
		return mustCompactJSON(out), false

	case "linshu_server_metrics":
		ip := s.resolveExternalServerIP(user.ID, strField(args, "server_ip"))
		if ip == "" {
			return "参数 server_ip 不能为空", true
		}
		tr := strField(args, "time_range")
		if tr == "" {
			tr = "1h"
		}
		summary := s.monitor.GetMetricsSummary(ip, tr)
		hist, _ := summary["history"].([]monitor.MetricPoint)
		cur := s.monitor.GetRealtime(ip)
		health := monitor.BuildHealthState(s.store, user.ID, ip, cur, hist)
		// Trim raw history array to last 12 points so LLM context stays lean
		recentPts := hist
		if len(recentPts) > 12 {
			recentPts = recentPts[len(recentPts)-12:]
		}
		return mustCompactJSON(map[string]any{
			"serverIp":      ip,
			"serverAlias":   s.store.GetServerAlias(user.ID, ip),
			"timeRange":     tr,
			"current":       cur,
			"healthState":   health,
			"summary":       summary["summary"],
			"historyPoints": len(hist),
			"recentSamples": recentPts,
		}), false

	case "linshu_list_alerts":
		f := store.InfoFilter{
			UserID:    user.ID,
			ServerIP:  s.resolveExternalServerIP(user.ID, strField(args, "server_ip")),
			RiskLevel: strField(args, "risk_level"),
		}
		if f.RiskLevel != "" {
			f.RiskLevel = monitor.NormalizeRiskLevel(f.RiskLevel)
		}
		limit := int(parseAnyInt64(args["limit"]))
		if limit <= 0 {
			limit = 15
		}
		if limit > 50 {
			limit = 50
		}
		infos, err := s.store.QueryInfos(f)
		if err != nil {
			return "查询告警失败: " + err.Error(), true
		}
		if len(infos) > limit {
			infos = infos[:limit]
		}
		aliases, _ := s.store.ListServerAliases(user.ID)
		compact := make([]map[string]any, 0, len(infos))
		for _, a := range infos {
			compact = append(compact, map[string]any{
				"id":               a.ID,
				"serverIp":         a.ServerIP,
				"serverAlias":      aliases[sshclient.NormalizeServerIP(a.ServerIP)],
				"component":        a.Component,
				"riskLevel":        a.RiskLevel,
				"errorSummary":     a.ErrorSummary,
				"analysisResult":   clipRunes(a.AnalysisResult, 400),
				"suggestedActions": a.SuggestedActions,
				"createdAt":        a.CreatedAt.Format("2006-01-02 15:04:05"),
			})
		}
		return mustCompactJSON(map[string]any{
			"count":  len(compact),
			"alerts": compact,
		}), false

	case "linshu_list_log_configs":
		filterIP := s.resolveExternalServerIP(user.ID, strField(args, "server_ip"))
		configs, err := s.store.ListUserConfigsByKey(user.ID, store.ConfigKeyErrorLogPath)
		if err != nil {
			return "查询日志配置失败: " + err.Error(), true
		}
		aliases, _ := s.store.ListServerAliases(user.ID)
		out := make([]map[string]any, 0, len(configs))
		for _, c := range configs {
			ip := sshclient.NormalizeServerIP(c.ServerIP)
			if filterIP != "" && ip != filterIP {
				continue
			}
			out = append(out, map[string]any{
				"id":          c.ID,
				"serverIp":    ip,
				"serverAlias": aliases[ip],
				"component":   c.Component,
				"logPath":     c.ConfigValue,
				"useSudo":     c.UseSudo,
				"enabled":     c.IsEnabled != 0,
			})
		}
		return mustCompactJSON(map[string]any{"count": len(out), "configs": out}), false

	case "linshu_read_project_log":
		ip, logPath, useSudo, target, err := s.resolveExternalLogTarget(user.ID, args)
		if err != nil {
			return err.Error(), true
		}
		lines := int(parseAnyInt64(args["lines"]))
		if lines <= 0 {
			lines = 120
		}
		if lines > 400 {
			lines = 400
		}
		keyword := strField(args, "keyword")
		content, err := s.diagnosis.FetchLog(ctx, target, logPath, useSudo, lines, keyword)
		if err != nil {
			return "读取日志失败: " + err.Error(), true
		}
		if content == "" {
			content = "(日志为空或未命中关键词)"
		}
		return mustCompactJSON(map[string]any{
			"serverIp":    ip,
			"serverAlias": s.store.GetServerAlias(user.ID, ip),
			"logPath":     logPath,
			"lines":       lines,
			"content":     clipRunes(content, 8000),
		}), false

	case "linshu_diagnose_log":
		ip, logPath, useSudo, target, err := s.resolveExternalLogTarget(user.ID, args)
		if err != nil {
			return err.Error(), true
		}
		comp := strField(args, "component")
		if comp == "" {
			comp = logPath
		}
		lines := int(parseAnyInt64(args["lines"]))
		if lines <= 0 {
			lines = 150
		}
		res, err := s.diagnosis.ExecuteDiagnosis(ctx, target, comp, logPath, useSudo, lines)
		if err != nil {
			return "日志诊断失败: " + err.Error(), true
		}
		return mustCompactJSON(map[string]any{
			"serverIp":         ip,
			"serverAlias":      s.store.GetServerAlias(user.ID, ip),
			"component":        comp,
			"logPath":          logPath,
			"riskLevel":        res["riskLevel"],
			"summary":          res["summary"],
			"analysisResult":   res["analysisResult"],
			"suggestedActions": res["suggestedActions"],
			"noLogData":        res["noLogData"],
		}), false

	case "linshu_server_notes":
		ip := s.resolveExternalServerIP(user.ID, strField(args, "server_ip"))
		if ip == "" {
			return "参数 server_ip 不能为空", true
		}
		if s.workspace == nil {
			return "工作区管理器未初始化", true
		}
		wsDir := s.workspace.DirFor(user.ID, ip)
		alias := s.store.GetServerAlias(user.ID, ip)
		if fn := strField(args, "filename"); fn != "" {
			note, err := s.workspace.ReadNote(wsDir, fn)
			if err != nil {
				return "读取笔记失败: " + err.Error(), true
			}
			return mustCompactJSON(map[string]any{
				"serverIp":    ip,
				"serverAlias": alias,
				"name":        note.Name,
				"size":        note.Size,
				"updatedAt":   note.UpdatedAt,
				"content":     note.Content,
			}), false
		}
		notes, err := s.workspace.ListNotes(wsDir)
		if err != nil {
			return "列出笔记失败: " + err.Error(), true
		}
		return mustCompactJSON(map[string]any{
			"serverIp":    ip,
			"serverAlias": alias,
			"count":       len(notes),
			"notes":       notes,
		}), false

	default:
		return "未知工具: " + name, true
	}
}

func (s *Server) resolveExternalLogTarget(userID int64, args map[string]any) (string, string, bool, sshclient.Target, error) {
	ip := s.resolveExternalServerIP(userID, strField(args, "server_ip"))
	if ip == "" {
		return "", "", false, sshclient.Target{}, fmt.Errorf("参数 server_ip 不能为空")
	}
	logPath := strField(args, "log_path")
	comp := strField(args, "component")
	useSudo, _ := args["use_sudo"].(bool)

	// If component name is given (or logPath omitted), resolve from user's configured error_log_path items
	if logPath == "" && comp != "" {
		if configs, err := s.store.ListUserConfigsByKey(userID, store.ConfigKeyErrorLogPath); err == nil {
			for _, c := range configs {
				if sshclient.NormalizeServerIP(c.ServerIP) == ip && strings.EqualFold(strings.TrimSpace(c.Component), comp) {
					logPath = c.ConfigValue
					useSudo = c.UseSudo
					break
				}
			}
		}
	}
	if logPath == "" {
		return "", "", false, sshclient.Target{}, fmt.Errorf("请提供 log_path（支持文件路径、docker:容器名、systemd:服务名）或已配置的 component 名称")
	}

	target := s.resolveSSHTarget(userID, ip, "", "", "")
	if target.Username == "" || (target.Password == "" && target.PrivateKey == "") {
		return "", "", false, sshclient.Target{}, fmt.Errorf("未找到服务器 %s 的已保存 SSH 凭据，请先在 Linshu-Ops 控制台接入该服务器", ip)
	}
	return ip, logPath, useSudo, target, nil
}

func externalMCPToolDefs() []map[string]any {
	return []map[string]any{
		{
			"name":        "linshu_overview",
			"description": "一键获取 Linshu-Ops 中所有已监控服务器的实时概览（CPU、内存、负载、磁盘、温度、健康评分 0-100、当前告警数、已配日志数和笔记数）。",
			"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
		},
		{
			"name":        "linshu_server_metrics",
			"description": "获取指定服务器的详细实时监控指标、健康状态与历史均值/峰值摘要。",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"server_ip":  map[string]any{"type": "string", "description": "服务器地址或已设置的服务器别名（如 127.0.0.1、186.244.238.93:9178 或 HomeNAS）"},
					"time_range": map[string]any{"type": "string", "description": "历史范围：15m / 30m / 1h / 6h / 24h，默认 1h"},
				},
				"required": []string{"server_ip"},
			},
		},
		{
			"name":        "linshu_list_alerts",
			"description": "查询近期服务器异常与日志诊断告警记录，可按服务器 IP 和风险等级（高/中/低）筛选。",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"server_ip":  map[string]any{"type": "string", "description": "可选：按服务器地址筛选"},
					"risk_level": map[string]any{"type": "string", "description": "可选：高 / 中 / 低"},
					"limit":      map[string]any{"type": "integer", "description": "返回条数，默认 15，最大 50"},
				},
			},
		},
		{
			"name":        "linshu_list_log_configs",
			"description": "列出已在 Linshu-Ops 中配置的项目/Docker/systemd 日志监控项（不含凭据）。",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"server_ip": map[string]any{"type": "string", "description": "可选：仅看指定服务器的日志配置"},
				},
			},
		},
		{
			"name":        "linshu_read_project_log",
			"description": "只读拉取目标服务器上某个项目/组件/容器/服务的最新日志尾部（支持文件路径、docker:容器名、systemd:服务名或已配置组件名）。",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"server_ip": map[string]any{"type": "string", "description": "目标服务器地址"},
					"component": map[string]any{"type": "string", "description": "可选：已配置的组件名"},
					"log_path":  map[string]any{"type": "string", "description": "可选：文件路径 / docker:容器名 / systemd:服务名"},
					"lines":     map[string]any{"type": "integer", "description": "拉取行数，默认 120，最大 400"},
					"keyword":   map[string]any{"type": "string", "description": "可选关键字过滤（如 error|warn）"},
					"use_sudo":  map[string]any{"type": "boolean", "description": "是否使用 sudo 读取"},
				},
				"required": []string{"server_ip"},
			},
		},
		{
			"name":        "linshu_diagnose_log",
			"description": "拉取指定服务器项目日志并调用 DeepSeek 4.1 进行结构化根因诊断与建议输出。",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"server_ip": map[string]any{"type": "string", "description": "目标服务器地址"},
					"component": map[string]any{"type": "string", "description": "可选：已配置的组件名"},
					"log_path":  map[string]any{"type": "string", "description": "可选：文件路径 / docker:容器名 / systemd:服务名"},
					"lines":     map[string]any{"type": "integer", "description": "分析末尾行数，默认 150"},
					"use_sudo":  map[string]any{"type": "boolean", "description": "是否使用 sudo 读取"},
				},
				"required": []string{"server_ip"},
			},
		},
		{
			"name":        "linshu_server_notes",
			"description": "查看指定服务器隔离工作区 notes/ 中的排障笔记列表或读取单篇笔记内容。",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"server_ip": map[string]any{"type": "string", "description": "目标服务器地址"},
					"filename":  map[string]any{"type": "string", "description": "可选：要读取的具体笔记文件名；留空返回文件列表"},
				},
				"required": []string{"server_ip"},
			},
		},
	}
}

func writeExtRPCResult(w http.ResponseWriter, id any, result any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"result":  result,
	})
}

func writeExtRPCError(w http.ResponseWriter, id any, code int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"error":   map[string]any{"code": code, "message": msg},
	})
}

func mustCompactJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	return string(b)
}

func clipRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[len(r)-max:]) + "\n...(已截断)"
}
