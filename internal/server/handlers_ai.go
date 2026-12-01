package server

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/hajimi11451/Linshu-Ops/internal/store"
)

func (s *Server) applyActiveAIProvider(p *store.AIProvider) {
	if p == nil {
		return
	}
	agentModel := strings.TrimSpace(p.AgentModel)
	if agentModel == "" {
		agentModel = p.Model
	}
	s.llm.UpdateConfig(p.BaseURL, p.APIKey, p.Model, agentModel)
	if s.opencode != nil && s.opencode.Manager() != nil {
		s.opencode.Manager().UpdateLLMConfig(p.BaseURL, p.APIKey, agentModel)
	}
}

func (s *Server) handleGetAISettings(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.ListAIProviders()
	if err != nil {
		writeCodeErr(w, http.StatusInternalServerError, "读取 AI 源失败: "+err.Error())
		return
	}
	var active *store.AIProvider
	for _, p := range list {
		if p.IsActive {
			active = p
			break
		}
	}
	writeOK(w, map[string]any{
		"providers":      list,
		"activeProvider": active,
		"current": map[string]any{
			"configured": s.llm.Configured(),
			"baseUrl":    s.llm.BaseURL(),
			"model":      s.llm.ModelName(),
			"agentModel": s.llm.AgentModelName(),
		},
	}, "")
}

func (s *Server) handleSaveAIProvider(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID         int64  `json:"id"`
		Name       string `json:"name"`
		BaseURL    string `json:"baseUrl"`
		APIKey     string `json:"apiKey"`
		Model      string `json:"model"`
		AgentModel string `json:"agentModel"`
		Activate   bool   `json:"activate"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeCodeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	p := &store.AIProvider{
		ID:         req.ID,
		Name:       req.Name,
		BaseURL:    req.BaseURL,
		APIKey:     req.APIKey,
		Model:      req.Model,
		AgentModel: req.AgentModel,
	}
	if err := s.store.SaveAIProvider(p, req.Activate); err != nil {
		writeCodeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if p.IsActive {
		s.applyActiveAIProvider(p)
	}
	msg := "AI 源已保存"
	if p.IsActive {
		msg = "AI 源已保存并立即生效"
	}
	writeOK(w, p, msg)
}

func (s *Server) handleActivateAIProvider(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("id")), 10, 64)
	if err != nil || id <= 0 {
		writeCodeErr(w, http.StatusBadRequest, "无效的 AI 源 ID")
		return
	}
	p, err := s.store.ActivateAIProvider(id)
	if err != nil {
		writeCodeErr(w, http.StatusNotFound, "未找到对应的 AI 源")
		return
	}
	s.applyActiveAIProvider(p)
	writeOK(w, p, "已切换为当前 AI 源："+p.Name)
}

func (s *Server) handleDeleteAIProvider(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("id")), 10, 64)
	if err != nil || id <= 0 {
		writeCodeErr(w, http.StatusBadRequest, "无效的 AI 源 ID")
		return
	}
	nextActive, err := s.store.DeleteAIProvider(id)
	if err != nil {
		writeCodeErr(w, http.StatusNotFound, "未找到可删除的 AI 源")
		return
	}
	if nextActive != nil {
		s.applyActiveAIProvider(nextActive)
	}
	writeOK(w, map[string]any{"activeProvider": nextActive}, "AI 源已删除")
}

func (s *Server) resolveProviderTestCreds(providerID int64, baseURL, apiKey, model string) (string, string, string) {
	bu := strings.TrimSpace(baseURL)
	key := strings.TrimSpace(apiKey)
	m := strings.TrimSpace(model)
	if providerID > 0 {
		if saved, err := s.store.GetAIProviderByID(providerID); err == nil {
			if bu == "" {
				bu = saved.BaseURL
			}
			if key == "" {
				key = saved.APIKey
			}
			if m == "" {
				m = saved.Model
			}
		}
	}
	return bu, key, m
}

func (s *Server) handleTestAIProvider(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ProviderID int64  `json:"providerId"`
		BaseURL    string `json:"baseUrl"`
		APIKey     string `json:"apiKey"`
		Model      string `json:"model"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeCodeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	bu, key, m := s.resolveProviderTestCreds(req.ProviderID, req.BaseURL, req.APIKey, req.Model)
	reply, latencyMs, err := s.llm.TestConnection(r.Context(), bu, key, m)
	if err != nil {
		writeCodeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeOK(w, map[string]any{
		"ok":        true,
		"reply":     reply,
		"latencyMs": latencyMs,
		"model":     m,
	}, "连通性测试成功")
}

func (s *Server) handleFetchAIModels(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ProviderID int64  `json:"providerId"`
		BaseURL    string `json:"baseUrl"`
		APIKey     string `json:"apiKey"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeCodeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	bu, key, _ := s.resolveProviderTestCreds(req.ProviderID, req.BaseURL, req.APIKey, "")
	models, err := s.llm.FetchModels(r.Context(), bu, key)
	if err != nil {
		writeCodeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeOK(w, map[string]any{"models": models, "count": len(models)}, "")
}
