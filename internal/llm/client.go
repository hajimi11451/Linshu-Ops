package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

// EndpointConfig holds one AI provider's connection details (OpenAI-compatible, Anthropic Claude, or Google Gemini).
type EndpointConfig struct {
	APIType string // "openai" | "anthropic" | "gemini"
	BaseURL string
	APIKey  string
	Model   string
}

func normalizeAPIType(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "anthropic", "claude":
		return "anthropic"
	case "gemini", "google":
		return "gemini"
	default:
		return "openai"
	}
}

// Message represents an OpenAI-compatible chat message (used across all three wire protocols).
type Message struct {
	Role             string     `json:"role"`
	Content          string     `json:"content"`
	ReasoningContent string     `json:"reasoning_content,omitempty"`
	ToolCalls        []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID       string     `json:"tool_call_id,omitempty"`
	Name             string     `json:"name,omitempty"`
}

type ToolCall struct {
	ID       string           `json:"id"`
	Type     string           `json:"type"`
	Function ToolCallFunction `json:"function"`
}

type ToolCallFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// LogAnalysis is the structured JSON output returned by the log-diagnosis AI.
type LogAnalysis struct {
	Component        string   `json:"component"`
	ErrorSummary     string   `json:"errorSummary"`
	AnalysisResult   string   `json:"analysisResult"`
	SuggestedActions []string `json:"suggestedActions"`
	RiskLevel        string   `json:"riskLevel"`
}

// Client manages hot-swappable AI endpoints for two independent roles:
//   - diagnosis: automated & manual project log analysis (can use any cheap/fast OpenAI/Claude/Gemini source)
//   - agent:     interactive Ops Assistant & intent routing
type Client struct {
	mu         sync.RWMutex
	diagnosis  EndpointConfig
	agent      EndpointConfig
	httpClient *http.Client
	rag        *RAGStore
}

func NewClient(baseURL, apiKey, model, agentModel string, timeout time.Duration, rag *RAGStore) *Client {
	if timeout <= 0 {
		timeout = 90 * time.Second
	}
	c := &Client{
		httpClient: &http.Client{Timeout: timeout},
		rag:        rag,
	}
	c.UpdateConfig(baseURL, apiKey, model, agentModel)
	return c
}

// UpdateConfig sets both diagnosis and agent endpoints from legacy single-provider fields.
func (c *Client) UpdateConfig(baseURL, apiKey, model, agentModel string) {
	bu := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if bu == "" {
		bu = "https://api.deepseek.com"
	}
	m := strings.TrimSpace(model)
	if m == "" {
		m = "deepseek-flash"
	}
	am := strings.TrimSpace(agentModel)
	if am == "" {
		am = m
	}
	epDiag := EndpointConfig{APIType: "openai", BaseURL: bu, APIKey: strings.TrimSpace(apiKey), Model: m}
	epAgent := EndpointConfig{APIType: "openai", BaseURL: bu, APIKey: strings.TrimSpace(apiKey), Model: am}
	c.mu.Lock()
	c.diagnosis = epDiag
	c.agent = epAgent
	c.mu.Unlock()
}

// UpdateDiagnosisEndpoint hot-swaps only the log-diagnosis AI endpoint.
func (c *Client) UpdateDiagnosisEndpoint(ep EndpointConfig) {
	ep.APIType = normalizeAPIType(ep.APIType)
	ep.BaseURL = strings.TrimRight(strings.TrimSpace(ep.BaseURL), "/")
	ep.APIKey = strings.TrimSpace(ep.APIKey)
	ep.Model = strings.TrimSpace(ep.Model)
	c.mu.Lock()
	c.diagnosis = ep
	c.mu.Unlock()
}

// UpdateAgentEndpoint hot-swaps only the ops-assistant AI endpoint.
func (c *Client) UpdateAgentEndpoint(ep EndpointConfig) {
	ep.APIType = normalizeAPIType(ep.APIType)
	ep.BaseURL = strings.TrimRight(strings.TrimSpace(ep.BaseURL), "/")
	ep.APIKey = strings.TrimSpace(ep.APIKey)
	ep.Model = strings.TrimSpace(ep.Model)
	c.mu.Lock()
	c.agent = ep
	c.mu.Unlock()
}

func (c *Client) DiagnosisEndpoint() EndpointConfig {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.diagnosis
}

func (c *Client) AgentEndpoint() EndpointConfig {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.agent
}

func isValidAPIKey(key string) bool {
	k := strings.TrimSpace(key)
	return k != "" && !strings.HasPrefix(k, "sk-your-")
}

func (c *Client) Configured() bool {
	d := c.DiagnosisEndpoint()
	a := c.AgentEndpoint()
	return isValidAPIKey(d.APIKey) || isValidAPIKey(a.APIKey)
}

func (c *Client) DiagnosisConfigured() bool {
	return isValidAPIKey(c.DiagnosisEndpoint().APIKey)
}

func (c *Client) ModelName() string {
	return c.DiagnosisEndpoint().Model
}

func (c *Client) AgentModelName() string {
	return c.AgentEndpoint().Model
}

func (c *Client) BaseURL() string {
	return c.DiagnosisEndpoint().BaseURL
}

// ResolveRequestURL mirrors Chatbox/Cherry Studio URL handling:
//   - Trailing '#' forces verbatim path (disables auto /v1 append).
//   - For OpenAI-compatible hosts with no path (except api.deepseek.com), auto-appends /v1/chat/completions.
func ResolveRequestURL(apiType, baseURL, model string) string {
	bu := strings.TrimSpace(baseURL)
	if strings.HasSuffix(bu, "#") {
		return strings.TrimSuffix(bu, "#")
	}
	bu = strings.TrimRight(bu, "/")
	switch normalizeAPIType(apiType) {
	case "anthropic":
		if strings.HasSuffix(bu, "/messages") {
			return bu
		}
		if strings.HasSuffix(bu, "/v1") {
			return bu + "/messages"
		}
		return bu + "/v1/messages"
	case "gemini":
		m := strings.TrimPrefix(strings.TrimSpace(model), "models/")
		if m == "" {
			m = "gemini-2.5-flash"
		}
		if strings.Contains(bu, ":generateContent") {
			return bu
		}
		if strings.HasSuffix(bu, "/v1beta") || strings.HasSuffix(bu, "/v1") {
			return fmt.Sprintf("%s/models/%s:generateContent", bu, url.PathEscape(m))
		}
		return fmt.Sprintf("%s/v1beta/models/%s:generateContent", bu, url.PathEscape(m))
	default:
		if strings.HasSuffix(bu, "/chat/completions") {
			return bu
		}
		if u, err := url.Parse(bu); err == nil {
			cleanPath := strings.TrimRight(u.Path, "/")
			if cleanPath == "" && !strings.Contains(strings.ToLower(u.Host), "api.deepseek.com") {
				return bu + "/v1/chat/completions"
			}
		}
		return bu + "/chat/completions"
	}
}

func resolveModelsURL(apiType, baseURL string) string {
	bu := strings.TrimRight(strings.TrimSuffix(strings.TrimSpace(baseURL), "#"), "/")
	switch normalizeAPIType(apiType) {
	case "anthropic":
		bu = strings.TrimSuffix(bu, "/messages")
		if strings.HasSuffix(bu, "/v1") {
			return bu + "/models"
		}
		return bu + "/v1/models"
	case "gemini":
		if strings.HasSuffix(bu, "/v1beta") || strings.HasSuffix(bu, "/v1") {
			return bu + "/models"
		}
		return bu + "/v1beta/models"
	default:
		bu = strings.TrimSuffix(bu, "/chat/completions")
		if u, err := url.Parse(bu); err == nil {
			cleanPath := strings.TrimRight(u.Path, "/")
			if cleanPath == "" && !strings.Contains(strings.ToLower(u.Host), "api.deepseek.com") {
				return bu + "/v1/models"
			}
		}
		return bu + "/models"
	}
}

type chatCompletionReq struct {
	Model           string           `json:"model"`
	Messages        []Message        `json:"messages"`
	Tools           []map[string]any `json:"tools,omitempty"`
	Temperature     *float64         `json:"temperature,omitempty"`
	ReasoningEffort string           `json:"reasoning_effort,omitempty"`
	ResponseFormat  map[string]any   `json:"response_format,omitempty"`
}

type chatCompletionResp struct {
	Choices []struct {
		Message      Message `json:"message"`
		FinishReason string  `json:"finish_reason"`
	} `json:"choices"`
	Error *struct {
		Message string `json:"message"`
		Type    string `json:"type"`
	} `json:"error,omitempty"`
}

// Complete executes using the diagnosis endpoint (backward compatible for tests & general calls).
func (c *Client) Complete(ctx context.Context, model string, messages []Message, tools []map[string]any, jsonMode bool) (Message, error) {
	ep := c.DiagnosisEndpoint()
	if strings.TrimSpace(model) != "" {
		ep.Model = strings.TrimSpace(model)
	}
	return c.completeEndpoint(ctx, ep, messages, tools, jsonMode)
}

// CompleteAgent executes using the dedicated Ops Assistant endpoint (with tool-calling support).
func (c *Client) CompleteAgent(ctx context.Context, messages []Message, tools []map[string]any) (Message, error) {
	ep := c.AgentEndpoint()
	return c.completeEndpoint(ctx, ep, messages, tools, false)
}

// TestConnection verifies an arbitrary endpoint (OpenAI / Anthropic / Gemini) with a minimal ping.
func (c *Client) TestConnection(ctx context.Context, ep EndpointConfig) (string, int64, error) {
	ep.APIType = normalizeAPIType(ep.APIType)
	if strings.TrimSpace(ep.BaseURL) == "" || strings.TrimSpace(ep.APIKey) == "" || strings.TrimSpace(ep.Model) == "" {
		return "", 0, errors.New("请填写完整的 Base URL、API Key 和模型名称")
	}
	testCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	start := time.Now()
	msg, err := c.completeEndpoint(testCtx, ep, []Message{
		{Role: "user", Content: "Reply with OK only."},
	}, nil, false)
	elapsed := time.Since(start).Milliseconds()
	if err != nil {
		return "", elapsed, err
	}
	return strings.TrimSpace(msg.Content), elapsed, nil
}

// FetchModels queries the provider's model-listing endpoint across OpenAI, Anthropic, and Gemini protocols.
func (c *Client) FetchModels(ctx context.Context, ep EndpointConfig) ([]string, error) {
	ep.APIType = normalizeAPIType(ep.APIType)
	if strings.TrimSpace(ep.BaseURL) == "" || strings.TrimSpace(ep.APIKey) == "" {
		return nil, errors.New("请先填写 Base URL 与 API Key")
	}
	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, resolveModelsURL(ep.APIType, ep.BaseURL), nil)
	if err != nil {
		return nil, err
	}
	switch ep.APIType {
	case "anthropic":
		req.Header.Set("x-api-key", strings.TrimSpace(ep.APIKey))
		req.Header.Set("anthropic-version", "2023-06-01")
	case "gemini":
		req.Header.Set("x-goog-api-key", strings.TrimSpace(ep.APIKey))
	default:
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(ep.APIKey))
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("拉取模型列表失败: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("拉取模型失败 (HTTP %d): %s", resp.StatusCode, truncate(string(body), 200))
	}

	seen := map[string]bool{}
	var models []string
	add := func(id string) {
		id = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(id), "models/"))
		if id != "" && !seen[id] {
			seen[id] = true
			models = append(models, id)
		}
	}

	if ep.APIType == "gemini" {
		var parsed struct {
			Models []struct {
				Name string `json:"name"`
			} `json:"models"`
		}
		if err := json.Unmarshal(body, &parsed); err != nil {
			return nil, fmt.Errorf("解析 Gemini 模型列表失败: %w", err)
		}
		for _, m := range parsed.Models {
			add(m.Name)
		}
	} else {
		var parsed struct {
			Data []struct {
				ID string `json:"id"`
			} `json:"data"`
		}
		if err := json.Unmarshal(body, &parsed); err != nil {
			return nil, fmt.Errorf("解析模型列表失败: %w", err)
		}
		for _, item := range parsed.Data {
			add(item.ID)
		}
	}
	sort.Strings(models)
	return models, nil
}

func (c *Client) completeEndpoint(ctx context.Context, ep EndpointConfig, messages []Message, tools []map[string]any, jsonMode bool) (Message, error) {
	if !isValidAPIKey(ep.APIKey) {
		return Message{}, errors.New("未配置 AI API Key（请前往「AI 模型」设置页配置 AI 源与密钥）")
	}
	switch normalizeAPIType(ep.APIType) {
	case "anthropic":
		return c.completeAnthropic(ctx, ep, messages)
	case "gemini":
		return c.completeGemini(ctx, ep, messages, jsonMode)
	default:
		return c.completeOpenAI(ctx, ep, messages, tools, jsonMode)
	}
}

func (c *Client) completeOpenAI(ctx context.Context, ep EndpointConfig, messages []Message, tools []map[string]any, jsonMode bool) (Message, error) {
	msg, status, err := c.doOpenAIRequest(ctx, ep, messages, tools, jsonMode)
	// Automatic fallback: many third-party OpenAI relays/models reject response_format=json_object with 400/422.
	if err != nil && jsonMode && (status == http.StatusBadRequest || status == http.StatusUnprocessableEntity) {
		msg2, _, err2 := c.doOpenAIRequest(ctx, ep, messages, tools, false)
		if err2 == nil {
			return msg2, nil
		}
	}
	return msg, err
}

func (c *Client) doOpenAIRequest(ctx context.Context, ep EndpointConfig, messages []Message, tools []map[string]any, jsonMode bool) (Message, int, error) {
	temp := 0.2
	reqBody := chatCompletionReq{
		Model:       ep.Model,
		Messages:    messages,
		Tools:       tools,
		Temperature: &temp,
	}
	if strings.Contains(strings.ToLower(ep.BaseURL), "deepseek.com") && strings.HasPrefix(strings.ToLower(ep.Model), "deepseek-") {
		reqBody.ReasoningEffort = "low"
	}
	if jsonMode {
		reqBody.ResponseFormat = map[string]any{"type": "json_object"}
	}

	payload, err := json.Marshal(reqBody)
	if err != nil {
		return Message{}, 0, err
	}

	endpointURL := ResolveRequestURL("openai", ep.BaseURL, ep.Model)
	var lastErr error
	lastStatus := 0
	for attempt := 0; attempt < 3; attempt++ {
		if ctx.Err() != nil {
			return Message{}, lastStatus, ctx.Err()
		}
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return Message{}, lastStatus, ctx.Err()
			case <-time.After(time.Duration(attempt) * 1200 * time.Millisecond):
			}
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpointURL, bytes.NewReader(payload))
		if err != nil {
			return Message{}, 0, err
		}
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(ep.APIKey))
		req.Header.Set("Content-Type", "application/json")

		resp, err := c.httpClient.Do(req)
		if err != nil {
			lastErr = fmt.Errorf("LLM 请求失败: %w", err)
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
		_ = resp.Body.Close()
		lastStatus = resp.StatusCode

		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			return Message{}, resp.StatusCode, fmt.Errorf("AI API 鉴权失败 (HTTP %d)，请检查 API Key", resp.StatusCode)
		}
		if resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests {
			lastErr = fmt.Errorf("LLM 服务端暂时不可用 (HTTP %d): %s", resp.StatusCode, truncate(string(body), 200))
			continue
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return Message{}, resp.StatusCode, fmt.Errorf("LLM 接口错误 (HTTP %d): %s", resp.StatusCode, truncate(string(body), 300))
		}

		var parsed chatCompletionResp
		if err := json.Unmarshal(body, &parsed); err != nil {
			lastErr = fmt.Errorf("解析 LLM 响应失败: %w", err)
			continue
		}
		if parsed.Error != nil {
			return Message{}, resp.StatusCode, fmt.Errorf("LLM 错误: %s", parsed.Error.Message)
		}
		if len(parsed.Choices) == 0 {
			return Message{}, resp.StatusCode, errors.New("LLM 返回空结果")
		}
		return parsed.Choices[0].Message, resp.StatusCode, nil
	}
	return Message{}, lastStatus, lastErr
}

// completeAnthropic calls Anthropic Messages API (/v1/messages) for official Claude or Anthropic-compatible relays.
func (c *Client) completeAnthropic(ctx context.Context, ep EndpointConfig, messages []Message) (Message, error) {
	var sysParts []string
	var apiMsgs []map[string]any
	for _, m := range messages {
		if m.Role == "system" {
			if strings.TrimSpace(m.Content) != "" {
				sysParts = append(sysParts, m.Content)
			}
			continue
		}
		role := m.Role
		if role != "assistant" {
			role = "user"
		}
		apiMsgs = append(apiMsgs, map[string]any{"role": role, "content": m.Content})
	}
	if len(apiMsgs) == 0 {
		apiMsgs = append(apiMsgs, map[string]any{"role": "user", "content": "Hello"})
	}
	reqBody := map[string]any{
		"model":       ep.Model,
		"max_tokens":  2048,
		"temperature": 0.2,
		"messages":    apiMsgs,
	}
	if len(sysParts) > 0 {
		reqBody["system"] = strings.Join(sysParts, "\n\n")
	}
	payload, _ := json.Marshal(reqBody)
	endpointURL := ResolveRequestURL("anthropic", ep.BaseURL, ep.Model)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpointURL, bytes.NewReader(payload))
	if err != nil {
		return Message{}, err
	}
	req.Header.Set("x-api-key", strings.TrimSpace(ep.APIKey))
	req.Header.Set("anthropic-version", "2023-06-01")
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return Message{}, fmt.Errorf("Anthropic 请求失败: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return Message{}, fmt.Errorf("Anthropic 接口错误 (HTTP %d): %s", resp.StatusCode, truncate(string(body), 300))
	}
	var parsed struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error,omitempty"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return Message{}, fmt.Errorf("解析 Anthropic 响应失败: %w", err)
	}
	if parsed.Error != nil {
		return Message{}, fmt.Errorf("Anthropic 错误: %s", parsed.Error.Message)
	}
	var out []string
	for _, block := range parsed.Content {
		if block.Type == "text" && strings.TrimSpace(block.Text) != "" {
			out = append(out, block.Text)
		}
	}
	return Message{Role: "assistant", Content: strings.Join(out, "\n")}, nil
}

// completeGemini calls Google Gemini native generateContent API (/v1beta/models/{model}:generateContent).
func (c *Client) completeGemini(ctx context.Context, ep EndpointConfig, messages []Message, jsonMode bool) (Message, error) {
	msg, status, err := c.doGeminiRequest(ctx, ep, messages, jsonMode)
	if err != nil && jsonMode && (status == http.StatusBadRequest || status == http.StatusUnprocessableEntity) {
		msg2, _, err2 := c.doGeminiRequest(ctx, ep, messages, false)
		if err2 == nil {
			return msg2, nil
		}
	}
	return msg, err
}

func (c *Client) doGeminiRequest(ctx context.Context, ep EndpointConfig, messages []Message, jsonMode bool) (Message, int, error) {
	var sysParts []string
	var contents []map[string]any
	for _, m := range messages {
		if m.Role == "system" {
			if strings.TrimSpace(m.Content) != "" {
				sysParts = append(sysParts, m.Content)
			}
			continue
		}
		role := "user"
		if m.Role == "assistant" {
			role = "model"
		}
		contents = append(contents, map[string]any{
			"role":  role,
			"parts": []map[string]string{{"text": m.Content}},
		})
	}
	if len(contents) == 0 {
		contents = append(contents, map[string]any{"role": "user", "parts": []map[string]string{{"text": "Hello"}}})
	}
	genCfg := map[string]any{"temperature": 0.2}
	if jsonMode {
		genCfg["responseMimeType"] = "application/json"
	}
	reqBody := map[string]any{
		"contents":         contents,
		"generationConfig": genCfg,
	}
	if len(sysParts) > 0 {
		reqBody["systemInstruction"] = map[string]any{
			"parts": []map[string]string{{"text": strings.Join(sysParts, "\n\n")}},
		}
	}
	payload, _ := json.Marshal(reqBody)
	endpointURL := ResolveRequestURL("gemini", ep.BaseURL, ep.Model)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpointURL, bytes.NewReader(payload))
	if err != nil {
		return Message{}, 0, err
	}
	req.Header.Set("x-goog-api-key", strings.TrimSpace(ep.APIKey))
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return Message{}, 0, fmt.Errorf("Gemini 请求失败: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return Message{}, resp.StatusCode, fmt.Errorf("Gemini 接口错误 (HTTP %d): %s", resp.StatusCode, truncate(string(body), 300))
	}
	var parsed struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error,omitempty"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return Message{}, resp.StatusCode, fmt.Errorf("解析 Gemini 响应失败: %w", err)
	}
	if parsed.Error != nil {
		return Message{}, resp.StatusCode, fmt.Errorf("Gemini 错误: %s", parsed.Error.Message)
	}
	if len(parsed.Candidates) == 0 {
		return Message{}, resp.StatusCode, errors.New("Gemini 返回空结果")
	}
	var out []string
	for _, p := range parsed.Candidates[0].Content.Parts {
		if strings.TrimSpace(p.Text) != "" {
			out = append(out, p.Text)
		}
	}
	return Message{Role: "assistant", Content: strings.Join(out, "\n")}, resp.StatusCode, nil
}

// Chat answers general Linux / server ops questions using the active Ops Assistant endpoint & RAG context.
func (c *Client) Chat(ctx context.Context, userQuery string) (string, error) {
	sys := "你是灵枢智能运维助手（Linshu-Ops），专注 Linux 服务器状态巡检、项目日志排错与轻量自动化运维。请用简洁清晰的中文回答，给出可执行、安全的排查步骤。"
	if c.rag != nil {
		if kb := c.rag.Read(); kb != "" {
			sys += "\n\n运维知识库参考：\n" + kb
		}
	}
	msg, err := c.CompleteAgent(ctx, []Message{
		{Role: "system", Content: sys},
		{Role: "user", Content: truncate(userQuery, 12000)},
	}, nil)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(msg.Content), nil
}

// AnalyzeLog asks the dedicated log-diagnosis AI to inspect project/service logs and return strict JSON.
func (c *Client) AnalyzeLog(ctx context.Context, component, logContent string) (LogAnalysis, string, error) {
	return c.AnalyzeLogWith(ctx, c.DiagnosisEndpoint(), component, logContent)
}

// AnalyzeLogWith runs structured log root-cause analysis against an explicit EndpointConfig
// (used both by default diagnosis role and by on-demand provider override in the Log Viewer drawer).
func (c *Client) AnalyzeLogWith(ctx context.Context, ep EndpointConfig, component, logContent string) (LogAnalysis, string, error) {
	sys := "你是一名资深 Linux 运维与项目排障专家。请分析提供的日志片段，判断是否存在真实异常。\n"
	if c.rag != nil {
		if kb := c.rag.Read(); kb != "" {
			sys += "参考运维知识库：\n" + kb + "\n\n"
		}
	}
	sys += `请严格遵守以下 JSON 输出格式：
1. 只返回一个 JSON 对象，字段固定为：component, errorSummary, analysisResult, suggestedActions, riskLevel。
2. riskLevel 只能是 "高"、"中"、"低"、"无" 四个汉字之一。
3. suggestedActions 是最多 4 条独立中文建议的字符串数组。
4. 如果日志正常或仅含普通信息日志，errorSummary 与 analysisResult 返回 "无"，suggestedActions 返回 []，riskLevel 返回 "无"。
5. 不要输出 Markdown 代码块或其他多余文本。`

	prompt := fmt.Sprintf("目标组件/项目：%s\n\n日志内容：\n%s", component, truncate(logContent, 14000))
	msg, err := c.completeEndpoint(ctx, ep, []Message{
		{Role: "system", Content: sys},
		{Role: "user", Content: prompt},
	}, nil, true)
	if err != nil {
		return LogAnalysis{}, "", err
	}

	cleaned := ExtractJSON(msg.Content)
	var out LogAnalysis
	if err := json.Unmarshal([]byte(cleaned), &out); err != nil {
		return LogAnalysis{
			Component:        component,
			ErrorSummary:     "AI 返回非结构化分析",
			AnalysisResult:   strings.TrimSpace(msg.Content),
			SuggestedActions: []string{"检查原始日志上下文"},
			RiskLevel:        "低",
		}, cleaned, nil
	}
	if strings.TrimSpace(out.Component) == "" {
		out.Component = component
	}
	if out.SuggestedActions == nil {
		out.SuggestedActions = []string{}
	}
	return out, cleaned, nil
}

// ClassifyIntent classifies whether a user prompt requires remote SSH execution ("execute") or pure Q&A ("chat").
func (c *Client) ClassifyIntent(ctx context.Context, query string) string {
	sys := `判断用户的运维请求意图，只返回 JSON：{"intent":"execute"} 或 {"intent":"chat"}。
规则：
- 需要查看当前服务器状态、CPU/内存/磁盘、查看进程/端口/容器/日志、排查故障或执行修复动作 -> "execute"
- 仅询问概念、原理、配置语法或泛化建议 -> "chat"`
	msg, err := c.completeEndpoint(ctx, c.AgentEndpoint(), []Message{
		{Role: "system", Content: sys},
		{Role: "user", Content: truncate(query, 2000)},
	}, nil, true)
	if err != nil {
		return "execute"
	}
	var parsed struct {
		Intent string `json:"intent"`
	}
	if err := json.Unmarshal([]byte(ExtractJSON(msg.Content)), &parsed); err == nil {
		if strings.EqualFold(strings.TrimSpace(parsed.Intent), "chat") {
			return "chat"
		}
	}
	return "execute"
}

// ExtractJSON strips optional markdown code fences and isolates the outer JSON object.
func ExtractJSON(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "```json")
	s = strings.TrimPrefix(s, "```")
	s = strings.TrimSuffix(s, "```")
	s = strings.TrimSpace(s)

	start := strings.IndexByte(s, '{')
	end := strings.LastIndexByte(s, '}')
	if start >= 0 && end > start {
		return s[start : end+1]
	}
	return s
}

func truncate(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[len(r)-maxRunes:])
}
