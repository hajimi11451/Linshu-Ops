package server

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/hajimi11451/Linshu-Ops/internal/llm"
	"github.com/hajimi11451/Linshu-Ops/internal/monitor"
	"github.com/hajimi11451/Linshu-Ops/internal/sshclient"
	"github.com/hajimi11451/Linshu-Ops/internal/store"
)

func (s *Server) resolveSSHTarget(userID int64, serverIP, username, password, privateKey string) sshclient.Target {
	normIP := sshclient.NormalizeServerIP(serverIP)
	t := sshclient.Target{
		Host:       normIP,
		Username:   strings.TrimSpace(username),
		Password:   password,
		PrivateKey: privateKey,
	}
	if t.Password == "" && t.PrivateKey == "" && normIP != "" {
		if saved, err := s.store.FindServerCredentials(userID, normIP); err == nil {
			if t.Username == "" {
				t.Username = saved.Username
			}
			t.Password = saved.Password
			t.PrivateKey = saved.PrivateKey
		}
	}
	return t
}

func (s *Server) handleDiscoverLogPath(w http.ResponseWriter, r *http.Request) {
	au := authUserFromCtx(r.Context())
	q := r.URL.Query()
	serverIP := q.Get("serverIp")
	component := q.Get("component")
	useSudo := strings.EqualFold(q.Get("useSudo"), "true")

	target := s.resolveSSHTarget(au.UserID, serverIP, q.Get("username"), q.Get("password"), q.Get("privateKey"))
	logPath, err := s.diagnosis.DiscoverLogPath(r.Context(), target, component, useSudo)
	if err != nil {
		writeCodeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeOK(w, map[string]any{
		"path":       logPath,
		"isVerified": true,
	}, "")
}

func (s *Server) handleAddConfig(w http.ResponseWriter, r *http.Request) {
	au := authUserFromCtx(r.Context())
	var req store.ComponentConfig
	if err := decodeJSON(r, &req); err != nil {
		writeCodeErr(w, http.StatusBadRequest, "请求参数解析失败")
		return
	}
	normIP := sshclient.NormalizeServerIP(req.ServerIP)
	if normIP == "" || strings.TrimSpace(req.Component) == "" {
		writeCodeErr(w, http.StatusBadRequest, "服务器地址与组件/项目名称不能为空")
		return
	}
	target := s.resolveSSHTarget(au.UserID, normIP, req.Username, req.Password, req.PrivateKey)
	if target.Username == "" || (target.Password == "" && target.PrivateKey == "") {
		writeCodeErr(w, http.StatusBadRequest, "请提供 SSH 用户名和密码或私钥（或先添加该服务器的系统监控）")
		return
	}

	logPath := strings.TrimSpace(req.ConfigValue)
	if logPath == "" {
		discovered, err := s.diagnosis.DiscoverLogPath(r.Context(), target, req.Component, req.UseSudo)
		if err != nil {
			writeCodeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		logPath = discovered
	} else {
		if err := sshclient.TestConnection(r.Context(), target); err != nil {
			writeCodeErr(w, http.StatusBadRequest, err.Error())
			return
		}
	}

	cfg := &store.ComponentConfig{
		UserID:      au.UserID,
		ServerIP:    normIP,
		Username:    target.Username,
		Password:    target.Password,
		PrivateKey:  target.PrivateKey,
		UseSudo:     req.UseSudo,
		Component:   strings.TrimSpace(req.Component),
		ConfigKey:   store.ConfigKeyErrorLogPath,
		ConfigValue: logPath,
		IsVerified:  1,
		IsEnabled:   1,
	}
	if err := s.store.UpsertConfig(cfg); err != nil {
		writeCodeErr(w, http.StatusInternalServerError, "保存配置失败: "+err.Error())
		return
	}
	writeOK(w, cfg, "配置添加成功")
}

func (s *Server) handleAddServerMonitor(w http.ResponseWriter, r *http.Request) {
	au := authUserFromCtx(r.Context())
	var req store.ComponentConfig
	if err := decodeJSON(r, &req); err != nil {
		writeCodeErr(w, http.StatusBadRequest, "请求参数解析失败")
		return
	}
	normIP := sshclient.NormalizeServerIP(req.ServerIP)
	if normIP == "" {
		writeCodeErr(w, http.StatusBadRequest, "服务器地址不能为空")
		return
	}
	target := s.resolveSSHTarget(au.UserID, normIP, req.Username, req.Password, req.PrivateKey)
	if target.Username == "" || (target.Password == "" && target.PrivateKey == "") {
		writeCodeErr(w, http.StatusBadRequest, "SSH 用户名与密码/私钥不能为空")
		return
	}

	settings := monitor.DefaultSettings()
	if req.CPUEnabled != nil {
		settings.CPUEnabled = *req.CPUEnabled
	}
	if req.MemEnabled != nil {
		settings.MemEnabled = *req.MemEnabled
	}
	if req.NetRxEnabled != nil {
		settings.NetRxEnabled = *req.NetRxEnabled
	}
	if req.NetTxEnabled != nil {
		settings.NetTxEnabled = *req.NetTxEnabled
	}
	if req.DiskReadEnabled != nil {
		settings.DiskReadEnabled = *req.DiskReadEnabled
	}
	if req.DiskWriteEnabled != nil {
		settings.DiskWriteEnabled = *req.DiskWriteEnabled
	}

	// Verify SSH & sample immediately
	metric, current, err := s.monitor.SampleOnce(r.Context(), target, settings)
	if err != nil {
		writeCodeErr(w, http.StatusBadRequest, "SSH 连通性或采样失败: "+err.Error())
		return
	}

	cfg := &store.ComponentConfig{
		UserID:      au.UserID,
		ServerIP:    normIP,
		Username:    target.Username,
		Password:    target.Password,
		PrivateKey:  target.PrivateKey,
		UseSudo:     req.UseSudo,
		Component:   "系统监控",
		ConfigKey:   store.ConfigKeySystemMonitor,
		ConfigValue: settings.ToJSON(),
		IsVerified:  1,
		IsEnabled:   1,
	}
	if err := s.store.UpsertConfig(cfg); err != nil {
		writeCodeErr(w, http.StatusInternalServerError, "保存服务器监控失败: "+err.Error())
		return
	}
	alias := strings.TrimSpace(req.ServerAlias)
	if alias != "" {
		_ = s.store.SetServerAlias(au.UserID, normIP, alias)
	} else {
		alias = s.store.GetServerAlias(au.UserID, normIP)
	}

	writeOK(w, map[string]any{
		"serverIp":    normIP,
		"serverAlias": alias,
		"component":   "系统监控",
		"sample": map[string]any{
			"success":         true,
			"serverIp":        normIP,
			"metric":          metric,
			"current":         current,
			"monitorSettings": settings.ToMap(),
		},
	}, "服务器监控添加成功")
}

func (s *Server) handleSetServerAlias(w http.ResponseWriter, r *http.Request) {
	au := authUserFromCtx(r.Context())
	var req struct {
		ServerIP string `json:"serverIp"`
		Alias    string `json:"alias"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeCodeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	normIP := sshclient.NormalizeServerIP(req.ServerIP)
	if normIP == "" {
		writeCodeErr(w, http.StatusBadRequest, "serverIp 不能为空")
		return
	}
	if err := s.store.SetServerAlias(au.UserID, normIP, req.Alias); err != nil {
		writeCodeErr(w, http.StatusInternalServerError, "保存别名失败: "+err.Error())
		return
	}
	savedAlias := s.store.GetServerAlias(au.UserID, normIP)
	if s.workspace != nil {
		go func(uid int64, ip string) {
			_, _ = s.workspace.EnsureWorkspace(uid, ip, s.monitor.GetRealtime(ip))
		}(au.UserID, normIP)
	}
	msg := "服务器别名已更新"
	if savedAlias == "" {
		msg = "已清除服务器别名"
	}
	writeOK(w, map[string]any{
		"serverIp": normIP,
		"alias":    savedAlias,
	}, msg)
}

func (s *Server) handleListServerAliases(w http.ResponseWriter, r *http.Request) {
	au := authUserFromCtx(r.Context())
	aliases, err := s.store.ListServerAliases(au.UserID)
	if err != nil {
		writeCodeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if aliases == nil {
		aliases = map[string]string{}
	}
	writeOK(w, aliases, "")
}

func (s *Server) handleStopServerMonitor(w http.ResponseWriter, r *http.Request) {
	s.setServerMonitorState(w, r, 0, "服务器监控已暂停")
}

func (s *Server) handleResumeServerMonitor(w http.ResponseWriter, r *http.Request) {
	s.setServerMonitorState(w, r, 1, "服务器监控已恢复")
}

func (s *Server) setServerMonitorState(w http.ResponseWriter, r *http.Request, enabled int, okMsg string) {
	au := authUserFromCtx(r.Context())
	var req struct {
		ServerIP string `json:"serverIp"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeCodeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	normIP := sshclient.NormalizeServerIP(req.ServerIP)
	if normIP == "" {
		writeCodeErr(w, http.StatusBadRequest, "serverIp 不能为空")
		return
	}
	if _, err := s.store.SetServerMonitorEnabled(au.UserID, normIP, enabled); err != nil {
		writeCodeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if enabled == 1 {
		go s.monitor.CollectAll(r.Context())
	}
	writeOK(w, map[string]any{"serverIp": normIP}, okMsg)
}

func (s *Server) handleListConfigs(w http.ResponseWriter, r *http.Request) {
	au := authUserFromCtx(r.Context())
	list, err := s.store.ListConfigsByUser(au.UserID)
	if err != nil {
		writeCodeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if list == nil {
		list = []*store.ComponentConfig{}
	}
	if aliases, err := s.store.ListServerAliases(au.UserID); err == nil && len(aliases) > 0 {
		for _, item := range list {
			item.ServerAlias = aliases[sshclient.NormalizeServerIP(item.ServerIP)]
		}
	}
	// Mask raw private keys in list response while keeping compatibility for saved connections
	writeOK(w, list, "")
}

func (s *Server) handleDeleteConfig(w http.ResponseWriter, r *http.Request) {
	au := authUserFromCtx(r.Context())
	var req struct {
		ID any `json:"id"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeCodeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	id := parseAnyInt64(req.ID)
	if id > 0 {
		_, _ = s.store.DeleteConfig(id, au.UserID)
	}
	writeOK(w, nil, "删除成功")
}

func (s *Server) handleUpdateConfigStatus(w http.ResponseWriter, r *http.Request) {
	au := authUserFromCtx(r.Context())
	var req struct {
		ID        any `json:"id"`
		IsEnabled any `json:"isEnabled"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeCodeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	id := parseAnyInt64(req.ID)
	enabled := int(parseAnyInt64(req.IsEnabled))
	if id <= 0 {
		writeCodeErr(w, http.StatusBadRequest, "缺少配置 ID")
		return
	}
	if _, err := s.store.UpdateConfigEnabled(id, au.UserID, enabled); err != nil {
		writeCodeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	msg := "监控已恢复"
	if enabled == 0 {
		msg = "监控已暂停"
	}
	writeOK(w, map[string]any{"id": id, "isEnabled": enabled}, msg)
}

// handleReadLogs lets users view live project/Docker/systemd logs without calling AI first.
func (s *Server) handleReadLogs(w http.ResponseWriter, r *http.Request) {
	au := authUserFromCtx(r.Context())
	var req struct {
		ConfigID   int64  `json:"configId"`
		ServerIP   string `json:"serverIp"`
		LogPath    string `json:"logPath"`
		Username   string `json:"username"`
		Password   string `json:"password"`
		PrivateKey string `json:"privateKey"`
		UseSudo    bool   `json:"useSudo"`
		Lines      int    `json:"lines"`
		Keyword    string `json:"keyword"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeCodeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}

	var target sshclient.Target
	logPath := strings.TrimSpace(req.LogPath)
	useSudo := req.UseSudo
	component := ""

	if req.ConfigID > 0 {
		cfg, err := s.store.GetConfigByID(req.ConfigID, au.UserID)
		if err != nil {
			writeCodeErr(w, http.StatusNotFound, "未找到对应的日志配置")
			return
		}
		target = s.resolveSSHTarget(au.UserID, cfg.ServerIP, cfg.Username, cfg.Password, cfg.PrivateKey)
		if logPath == "" {
			logPath = cfg.ConfigValue
		}
		useSudo = cfg.UseSudo
		component = cfg.Component
	} else {
		target = s.resolveSSHTarget(au.UserID, req.ServerIP, req.Username, req.Password, req.PrivateKey)
	}

	if req.Lines <= 0 {
		req.Lines = 150
	}
	content, err := s.diagnosis.FetchLog(r.Context(), target, logPath, useSudo, req.Lines, req.Keyword)
	if err != nil {
		writeCodeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeOK(w, map[string]any{
		"serverIp":  target.Host,
		"component": component,
		"logPath":   logPath,
		"lines":     req.Lines,
		"content":   content,
	}, "")
}

func (s *Server) handleExecuteDiagnosis(w http.ResponseWriter, r *http.Request) {
	au := authUserFromCtx(r.Context())
	var req struct {
		ConfigID   int64  `json:"configId"`
		ProviderID int64  `json:"providerId"`
		Model      string `json:"model"`
		ServerIP   string `json:"serverIp"`
		Component  string `json:"component"`
		LogPath    string `json:"logPath"`
		Username   string `json:"username"`
		Password   string `json:"password"`
		PrivateKey string `json:"privateKey"`
		UseSudo    bool   `json:"useSudo"`
		Lines      int    `json:"lines"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeCodeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}

	var target sshclient.Target
	logPath := strings.TrimSpace(req.LogPath)
	component := strings.TrimSpace(req.Component)
	useSudo := req.UseSudo

	if req.ConfigID > 0 {
		cfg, err := s.store.GetConfigByID(req.ConfigID, au.UserID)
		if err != nil {
			writeCodeErr(w, http.StatusNotFound, "未找到对应的日志配置")
			return
		}
		target = s.resolveSSHTarget(au.UserID, cfg.ServerIP, cfg.Username, cfg.Password, cfg.PrivateKey)
		if logPath == "" {
			logPath = cfg.ConfigValue
		}
		if component == "" {
			component = cfg.Component
		}
		useSudo = cfg.UseSudo
	} else {
		target = s.resolveSSHTarget(au.UserID, req.ServerIP, req.Username, req.Password, req.PrivateKey)
	}

	var override *llm.EndpointConfig
	if req.ProviderID > 0 {
		p, err := s.store.GetAIProviderByID(req.ProviderID)
		if err != nil {
			writeCodeErr(w, http.StatusNotFound, "未找到指定的 AI 源")
			return
		}
		ep := providerToEndpoint(p, false)
		if strings.TrimSpace(req.Model) != "" {
			ep.Model = strings.TrimSpace(req.Model)
		}
		override = &ep
	}

	result, err := s.diagnosis.ExecuteDiagnosisWithProvider(r.Context(), override, target, component, logPath, useSudo, req.Lines)
	if err != nil {
		writeCodeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeOK(w, result, "")
}

func (s *Server) handleAIChat(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Query string `json:"query"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeCodeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	answer, err := s.llm.Chat(r.Context(), req.Query)
	if err != nil {
		writeCodeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeOK(w, answer, "")
}

func (s *Server) handleAIAnalyze(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Component  string `json:"component"`
		LogContent string `json:"logContent"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeCodeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	comp := strings.TrimSpace(req.Component)
	if comp == "" {
		comp = "自定义日志"
	}
	_, rawJSON, err := s.llm.AnalyzeLog(r.Context(), comp, req.LogContent)
	if err != nil {
		writeCodeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeOK(w, rawJSON, "")
}

func (s *Server) handleConnectServer(w http.ResponseWriter, r *http.Request) {
	au := authUserFromCtx(r.Context())
	var req struct {
		IP         string `json:"ip"`
		User       string `json:"user"`
		Password   string `json:"password"`
		PrivateKey string `json:"privateKey"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeCodeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	target := s.resolveSSHTarget(au.UserID, req.IP, req.User, req.Password, req.PrivateKey)
	components, err := s.diagnosis.DetectComponents(r.Context(), target)
	if err != nil {
		writeCodeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeOK(w, components, "连接成功")
}

func parseAnyInt64(v any) int64 {
	switch x := v.(type) {
	case float64:
		return int64(x)
	case int64:
		return x
	case int:
		return int64(x)
	case string:
		n, _ := strconv.ParseInt(strings.TrimSpace(x), 10, 64)
		return n
	default:
		return 0
	}
}
