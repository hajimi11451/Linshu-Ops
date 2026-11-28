package server

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/hajimi11451/Linshu-Ops/internal/sshclient"
	"github.com/hajimi11451/Linshu-Ops/internal/store"
)

func (s *Server) handleOpsStatus(w http.ResponseWriter, r *http.Request) {
	var ocStatus any
	if s.opencode != nil && s.opencode.Manager() != nil {
		ocStatus = s.opencode.Manager().Status()
	}
	writeOK(w, map[string]any{
		"defaultRuntimeMode":  store.NormalizeRuntimeMode(s.cfg.OpenCodeDefaultMode),
		"defaultApprovalMode": store.NormalizeApprovalMode(s.cfg.DefaultApprovalMode),
		"llmModel":            s.llm.ModelName(),
		"llmConfigured":       s.llm.Configured(),
		"opencode":            ocStatus,
	}, "")
}

func (s *Server) handleStopOpenCode(w http.ResponseWriter, r *http.Request) {
	if s.opencode != nil && s.opencode.Manager() != nil {
		s.opencode.Manager().Stop()
	}
	writeOK(w, s.opencode.Manager().Status(), "OpenCode 进程已手动停止并回收内存")
}

func (s *Server) handleListOpsSessions(w http.ResponseWriter, r *http.Request) {
	au := authUserFromCtx(r.Context())
	serverIP := sshclient.NormalizeServerIP(r.URL.Query().Get("serverIp"))
	if serverIP == "" {
		writeOK(w, map[string]any{"sessions": []*store.ServerSession{}, "workspaceDir": ""}, "")
		return
	}

	wsDir, err := s.workspace.EnsureWorkspace(au.UserID, serverIP, s.monitor.GetRealtime(serverIP))
	if err != nil {
		writeCodeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	sessions, err := s.store.ListServerSessions(au.UserID, serverIP)
	if err != nil {
		writeCodeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if sessions == nil {
		sessions = []*store.ServerSession{}
	}
	notes, _ := s.workspace.ListNotes(wsDir)
	writeOK(w, map[string]any{
		"serverIp":     serverIP,
		"workspaceDir": wsDir,
		"sessions":     sessions,
		"notesCount":   len(notes),
	}, "")
}

func (s *Server) handleCreateOpsSession(w http.ResponseWriter, r *http.Request) {
	au := authUserFromCtx(r.Context())
	var req struct {
		ServerIP     string `json:"serverIp"`
		Title        string `json:"title"`
		RuntimeMode  string `json:"runtimeMode"`
		ApprovalMode string `json:"approvalMode"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeCodeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	serverIP := sshclient.NormalizeServerIP(req.ServerIP)
	if serverIP == "" {
		writeCodeErr(w, http.StatusBadRequest, "请先选择目标服务器")
		return
	}
	wsDir, err := s.workspace.EnsureWorkspace(au.UserID, serverIP, s.monitor.GetRealtime(serverIP))
	if err != nil {
		writeCodeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	rtMode := req.RuntimeMode
	if rtMode == "" {
		rtMode = s.cfg.OpenCodeDefaultMode
	}
	apMode := req.ApprovalMode
	if apMode == "" {
		apMode = s.cfg.DefaultApprovalMode
	}
	sess := &store.ServerSession{
		UserID:       au.UserID,
		ServerIP:     serverIP,
		Title:        strings.TrimSpace(req.Title),
		WorkspaceDir: wsDir,
		RuntimeMode:  store.NormalizeRuntimeMode(rtMode),
		ApprovalMode: store.NormalizeApprovalMode(apMode),
	}
	if err := s.store.CreateServerSession(sess); err != nil {
		writeCodeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeOK(w, sess, "已创建独立服务器会话")
}

func (s *Server) handleGetOpsSessionMessages(w http.ResponseWriter, r *http.Request) {
	au := authUserFromCtx(r.Context())
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if id <= 0 {
		writeCodeErr(w, http.StatusBadRequest, "无效会话 ID")
		return
	}
	sess, err := s.store.GetServerSession(id, au.UserID)
	if err != nil {
		writeCodeErr(w, http.StatusNotFound, "未找到该会话")
		return
	}
	msgs, err := s.store.ListSessionMessages(sess.ID, 200)
	if err != nil {
		writeCodeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if msgs == nil {
		msgs = []*store.SessionMessage{}
	}
	writeOK(w, map[string]any{
		"session":  sess,
		"messages": msgs,
	}, "")
}

func (s *Server) handleUpdateOpsSessionSettings(w http.ResponseWriter, r *http.Request) {
	au := authUserFromCtx(r.Context())
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if id <= 0 {
		writeCodeErr(w, http.StatusBadRequest, "无效会话 ID")
		return
	}
	sess, err := s.store.GetServerSession(id, au.UserID)
	if err != nil {
		writeCodeErr(w, http.StatusNotFound, "未找到该会话")
		return
	}
	var req struct {
		RuntimeMode  string `json:"runtimeMode"`
		ApprovalMode string `json:"approvalMode"`
		Title        string `json:"title"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeCodeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	rt := sess.RuntimeMode
	if req.RuntimeMode != "" {
		rt = store.NormalizeRuntimeMode(req.RuntimeMode)
	}
	ap := sess.ApprovalMode
	if req.ApprovalMode != "" {
		ap = store.NormalizeApprovalMode(req.ApprovalMode)
	}
	if err := s.store.UpdateServerSessionSettings(sess.ID, au.UserID, rt, ap, req.Title); err != nil {
		writeCodeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	sess.RuntimeMode = rt
	sess.ApprovalMode = ap
	if strings.TrimSpace(req.Title) != "" {
		sess.Title = strings.TrimSpace(req.Title)
	}
	writeOK(w, sess, "会话设置已更新")
}

func (s *Server) handleDeleteOpsSession(w http.ResponseWriter, r *http.Request) {
	au := authUserFromCtx(r.Context())
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if id > 0 {
		_, _ = s.store.DeleteServerSession(id, au.UserID)
	}
	writeOK(w, nil, "会话已删除")
}

func (s *Server) handleGetOpsNotes(w http.ResponseWriter, r *http.Request) {
	au := authUserFromCtx(r.Context())
	serverIP := sshclient.NormalizeServerIP(r.URL.Query().Get("serverIp"))
	if serverIP == "" {
		writeCodeErr(w, http.StatusBadRequest, "缺少 serverIp")
		return
	}
	wsDir, err := s.workspace.EnsureWorkspace(au.UserID, serverIP, s.monitor.GetRealtime(serverIP))
	if err != nil {
		writeCodeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if name := strings.TrimSpace(r.URL.Query().Get("name")); name != "" {
		note, err := s.workspace.ReadNote(wsDir, name)
		if err != nil {
			writeCodeErr(w, http.StatusNotFound, err.Error())
			return
		}
		writeOK(w, note, "")
		return
	}
	notes, err := s.workspace.ListNotes(wsDir)
	if err != nil {
		writeCodeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeOK(w, map[string]any{
		"serverIp":     serverIP,
		"workspaceDir": wsDir,
		"notes":        notes,
	}, "")
}

func (s *Server) handleSaveOpsNote(w http.ResponseWriter, r *http.Request) {
	au := authUserFromCtx(r.Context())
	var req struct {
		ServerIP string `json:"serverIp"`
		Filename string `json:"filename"`
		Content  string `json:"content"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeCodeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	serverIP := sshclient.NormalizeServerIP(req.ServerIP)
	if serverIP == "" {
		writeCodeErr(w, http.StatusBadRequest, "serverIp 不能为空")
		return
	}
	wsDir, err := s.workspace.EnsureWorkspace(au.UserID, serverIP, s.monitor.GetRealtime(serverIP))
	if err != nil {
		writeCodeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	note, err := s.workspace.SaveNote(wsDir, req.Filename, req.Content)
	if err != nil {
		writeCodeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeOK(w, note, "笔记已保存到当前服务器工作区")
}
