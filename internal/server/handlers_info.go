package server

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/hajimi11451/Linshu-Ops/internal/monitor"
	"github.com/hajimi11451/Linshu-Ops/internal/sshclient"
	"github.com/hajimi11451/Linshu-Ops/internal/store"
)

func (s *Server) hydrateInfoAliases(userID int64, list []*store.Information) {
	aliases, err := s.store.ListServerAliases(userID)
	if err != nil || len(aliases) == 0 {
		return
	}
	for _, item := range list {
		item.ServerAlias = aliases[sshclient.NormalizeServerIP(item.ServerIP)]
	}
}

func (s *Server) hydrateProcessAliases(userID int64, list []*store.UserProcess) {
	aliases, err := s.store.ListServerAliases(userID)
	if err != nil || len(aliases) == 0 {
		return
	}
	for _, item := range list {
		item.ServerAlias = aliases[sshclient.NormalizeServerIP(item.ServerIP)]
	}
}

func (s *Server) handleSelectAllInfo(w http.ResponseWriter, r *http.Request) {
	au := authUserFromCtx(r.Context())
	list, err := s.store.QueryInfos(store.InfoFilter{UserID: au.UserID})
	if err != nil {
		writeCodeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if list == nil {
		list = []*store.Information{}
	}
	s.hydrateInfoAliases(au.UserID, list)
	writeOK(w, list, "")
}

func (s *Server) handleSelectInfo(w http.ResponseWriter, r *http.Request) {
	au := authUserFromCtx(r.Context())
	var req map[string]string
	_ = decodeJSON(r, &req)

	f := store.InfoFilter{
		UserID:       au.UserID,
		ServerIP:     req["serverIp"],
		Component:    req["component"],
		ErrorSummary: req["errorSummary"],
	}
	if id, err := strconv.ParseInt(strings.TrimSpace(req["id"]), 10, 64); err == nil && id > 0 {
		f.ID = id
	}
	if rl := strings.TrimSpace(req["riskLevel"]); rl != "" {
		f.RiskLevel = monitor.NormalizeRiskLevel(rl)
	}
	f.StartTime = parseFlexibleTime(req["startTime"])
	f.EndTime = parseFlexibleTime(req["endTime"])

	list, err := s.store.QueryInfos(f)
	if err != nil {
		writeCodeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if list == nil {
		list = []*store.Information{}
	}
	s.hydrateInfoAliases(au.UserID, list)
	writeOK(w, list, "")
}

func (s *Server) handleInsertProcess(w http.ResponseWriter, r *http.Request) {
	au := authUserFromCtx(r.Context())
	var req map[string]string
	if err := decodeJSON(r, &req); err != nil {
		writeCodeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	problemLog := firstNonEmpty(req["problemLog"], req["problem"], req["issue"], req["rawLog"], req["logContent"], req["logInfo"])
	method := firstNonEmpty(req["processMethod"], req["method"], req["action"])
	if method == "" {
		writeCodeErr(w, http.StatusBadRequest, "处理方式不能为空")
		return
	}
	p := &store.UserProcess{
		UserID:        au.UserID,
		ServerIP:      strings.TrimSpace(req["serverIp"]),
		Component:     firstNonEmpty(req["component"], "系统运维"),
		ProblemLog:    problemLog,
		ProcessMethod: method,
		ProcessTime:   time.Now(),
	}
	if err := s.store.InsertProcess(p); err != nil {
		writeCodeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeOK(w, p, "记录保存成功")
}

func (s *Server) handleSelectAllProcess(w http.ResponseWriter, r *http.Request) {
	au := authUserFromCtx(r.Context())
	list, err := s.store.QueryProcesses(store.ProcessFilter{UserID: au.UserID})
	if err != nil {
		writeCodeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if list == nil {
		list = []*store.UserProcess{}
	}
	s.hydrateProcessAliases(au.UserID, list)
	writeOK(w, list, "")
}

func (s *Server) handleSelectProcess(w http.ResponseWriter, r *http.Request) {
	au := authUserFromCtx(r.Context())
	var req map[string]string
	_ = decodeJSON(r, &req)

	f := store.ProcessFilter{
		UserID:        au.UserID,
		ServerIP:      req["serverIp"],
		Component:     req["component"],
		ProcessMethod: req["processMethod"],
		StartTime:     parseFlexibleTime(req["startTime"]),
		EndTime:       parseFlexibleTime(req["endTime"]),
	}
	list, err := s.store.QueryProcesses(f)
	if err != nil {
		writeCodeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if list == nil {
		list = []*store.UserProcess{}
	}
	s.hydrateProcessAliases(au.UserID, list)
	writeOK(w, list, "")
}

func (s *Server) handleDeleteAllInfo(w http.ResponseWriter, r *http.Request) {
	au := authUserFromCtx(r.Context())
	n, err := s.store.DeleteAllInfo(au.UserID)
	if err != nil {
		writeCodeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeOK(w, n, "删除成功")
}

func (s *Server) handleDeleteInfo(w http.ResponseWriter, r *http.Request) {
	au := authUserFromCtx(r.Context())
	var req map[string]string
	_ = decodeJSON(r, &req)
	id, _ := strconv.ParseInt(strings.TrimSpace(req["id"]), 10, 64)
	n, err := s.store.DeleteInfo(id, au.UserID)
	if err != nil {
		writeCodeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	msg := "删除成功"
	if n == 0 {
		msg = "未找到可删除的告警"
	}
	writeOK(w, n, msg)
}

func (s *Server) handleDeleteInfoByServerIP(w http.ResponseWriter, r *http.Request) {
	au := authUserFromCtx(r.Context())
	var req map[string]string
	_ = decodeJSON(r, &req)
	n, err := s.store.DeleteInfoByServerIP(au.UserID, req["serverIp"])
	if err != nil {
		writeCodeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	msg := "删除成功"
	if n == 0 {
		msg = "未找到该服务器的告警"
	}
	writeOK(w, n, msg)
}

func parseFlexibleTime(raw string) *time.Time {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, raw, time.Local); err == nil {
			return &t
		}
	}
	return nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
