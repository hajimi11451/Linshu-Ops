package server

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/hajimi11451/Linshu-Ops/internal/llm"
	"github.com/hajimi11451/Linshu-Ops/internal/store"
)

func providerToEndpoint(p *store.AIProvider, forAgent bool) llm.EndpointConfig {
	model := strings.TrimSpace(p.Model)
	if forAgent && strings.TrimSpace(p.AgentModel) != "" {
		model = strings.TrimSpace(p.AgentModel)
	}
	return llm.EndpointConfig{
		APIType: p.APIType,
		BaseURL: p.BaseURL,
		APIKey:  p.APIKey,
		Model:   model,
	}
}

func (s *Server) syncAIRoleEndpoints() {
	if diagP, err := s.store.GetActiveAIProviderByRole("diagnosis"); err == nil && diagP != nil {
		s.llm.UpdateDiagnosisEndpoint(providerToEndpoint(diagP, false))
	}
	if agentP, err := s.store.GetActiveAIProviderByRole("agent"); err == nil && agentP != nil {
		ep := providerToEndpoint(agentP, true)
		s.llm.UpdateAgentEndpoint(ep)
		if s.opencode != nil && s.opencode.Manager() != nil {
			s.opencode.Manager().UpdateLLMConfig(ep.BaseURL, ep.APIKey, ep.Model)
		}
	}
}

func (s *Server) handleGetAISettings(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.ListAIProviders()
	if err != nil {
		writeCodeErr(w, http.StatusInternalServerError, "读取 AI 源失败: "+err.Error())
		return
	}
	var diagActive, agentActive *store.AIProvider
	for _, p := range list {
		if p.IsDiagnosisActive && diagActive == nil {
			diagActive = p
		}
		if p.IsAgentActive && agentActive == nil {
			agentActive = p
		}
	}
	diagEp := s.llm.DiagnosisEndpoint()
	agentEp := s.llm.AgentEndpoint()
	writeOK(w, map[string]any{
		"providers":         list,
		"activeProvider":    diagActive,
		"diagnosisProvider": diagActive,
		"agentProvider":     agentActive,
		"current": map[string]any{
			"configured":     s.llm.Configured(),
			"apiType":        diagEp.APIType,
			"baseUrl":        diagEp.BaseURL,
			"model":          diagEp.Model,
			"agentApiType":   agentEp.APIType,
			"agentBaseUrl":   agentEp.BaseURL,
			"agentModel":     agentEp.Model,
			"diagnosisReady": s.llm.DiagnosisConfigured(),
		},
	}, "")
}

func (s *Server) handleSaveAIProvider(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID           int64  `json:"id"`
		Name         string `json:"name"`
		APIType      string `json:"apiType"`
		BaseURL      string `json:"baseUrl"`
		APIKey       string `json:"apiKey"`
		Model        string `json:"model"`
		AgentModel   string `json:"agentModel"`
		Activate     bool   `json:"activate"`     // legacy shortcut -> "all"
		ActivateRole string `json:"activateRole"` // "all" | "diagnosis" | "agent" | "none"
	}
	if err := decodeJSON(r, &req); err != nil {
		writeCodeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	role := strings.ToLower(strings.TrimSpace(req.ActivateRole))
	if role == "" && req.Activate {
		role = "all"
	}
	p := &store.AIProvider{
		ID:         req.ID,
		Name:       req.Name,
		APIType:    req.APIType,
		BaseURL:    req.BaseURL,
		APIKey:     req.APIKey,
		Model:      req.Model,
		AgentModel: req.AgentModel,
	}
	if err := s.store.SaveAIProvider(p, role); err != nil {
		writeCodeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.syncAIRoleEndpoints()

	msg := "AI 源已保存"
	switch role {
	case "diagnosis":
		msg = "已保存并设为「日志诊断 AI」"
	case "agent":
		msg = "已保存并设为「灵枢助手 AI」"
	case "all":
		msg = "AI 源已保存并设为全局生效"
	}
	writeOK(w, p, msg)
}

func (s *Server) handleActivateAIProvider(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("id")), 10, 64)
	if err != nil || id <= 0 {
		writeCodeErr(w, http.StatusBadRequest, "无效的 AI 源 ID")
		return
	}
	var req struct {
		Role string `json:"role"` // "all" | "diagnosis" | "agent"
	}
	_ = decodeJSON(r, &req)
	role := strings.ToLower(strings.TrimSpace(req.Role))
	if role == "" {
		role = "all"
	}
	p, err := s.store.ActivateAIProviderRole(id, role)
	if err != nil {
		writeCodeErr(w, http.StatusNotFound, "未找到对应的 AI 源")
		return
	}
	s.syncAIRoleEndpoints()
	msg := "已设为全局 AI 源：" + p.Name
	if role == "diagnosis" {
		msg = "已将「日志诊断 AI」切换为：" + p.Name
	} else if role == "agent" {
		msg = "已将「灵枢助手 AI」切换为：" + p.Name
	}
	writeOK(w, p, msg)
}

func (s *Server) handleDeleteAIProvider(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("id")), 10, 64)
	if err != nil || id <= 0 {
		writeCodeErr(w, http.StatusBadRequest, "无效的 AI 源 ID")
		return
	}
	diagP, agentP, err := s.store.DeleteAIProvider(id)
	if err != nil {
		writeCodeErr(w, http.StatusNotFound, "未找到可删除的 AI 源")
		return
	}
	s.syncAIRoleEndpoints()
	writeOK(w, map[string]any{
		"diagnosisProvider": diagP,
		"agentProvider":     agentP,
	}, "AI 源已删除")
}

func (s *Server) resolveProviderTestCreds(providerID int64, apiType, baseURL, apiKey, model string) llm.EndpointConfig {
	ep := llm.EndpointConfig{
		APIType: strings.TrimSpace(apiType),
		BaseURL: strings.TrimSpace(baseURL),
		APIKey:  strings.TrimSpace(apiKey),
		Model:   strings.TrimSpace(model),
	}
	if providerID > 0 {
		if saved, err := s.store.GetAIProviderByID(providerID); err == nil {
			if ep.APIType == "" {
				ep.APIType = saved.APIType
			}
			if ep.BaseURL == "" {
				ep.BaseURL = saved.BaseURL
			}
			if ep.APIKey == "" {
				ep.APIKey = saved.APIKey
			}
			if ep.Model == "" {
				ep.Model = saved.Model
			}
		}
	}
	if ep.APIType == "" {
		ep.APIType = "openai"
	}
	return ep
}

func (s *Server) handleTestAIProvider(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ProviderID int64  `json:"providerId"`
		APIType    string `json:"apiType"`
		BaseURL    string `json:"baseUrl"`
		APIKey     string `json:"apiKey"`
		Model      string `json:"model"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeCodeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	ep := s.resolveProviderTestCreds(req.ProviderID, req.APIType, req.BaseURL, req.APIKey, req.Model)
	reply, latencyMs, err := s.llm.TestConnection(r.Context(), ep)
	if err != nil {
		writeCodeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeOK(w, map[string]any{
		"ok":         true,
		"reply":      reply,
		"latencyMs":  latencyMs,
		"model":      ep.Model,
		"apiType":    ep.APIType,
		"requestUrl": llm.ResolveRequestURL(ep.APIType, ep.BaseURL, ep.Model),
	}, "连通性测试成功")
}

func (s *Server) handleFetchAIModels(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ProviderID int64  `json:"providerId"`
		APIType    string `json:"apiType"`
		BaseURL    string `json:"baseUrl"`
		APIKey     string `json:"apiKey"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeCodeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	ep := s.resolveProviderTestCreds(req.ProviderID, req.APIType, req.BaseURL, req.APIKey, "")
	models, err := s.llm.FetchModels(r.Context(), ep)
	if err != nil {
		writeCodeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeOK(w, map[string]any{"models": models, "count": len(models)}, "")
}
