package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// Message represents an OpenAI-compatible chat message (used with DeepSeek V4.1 API).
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

// LogAnalysis is the structured JSON output returned by DeepSeek for log diagnosis.
type LogAnalysis struct {
	Component        string   `json:"component"`
	ErrorSummary     string   `json:"errorSummary"`
	AnalysisResult   string   `json:"analysisResult"`
	SuggestedActions []string `json:"suggestedActions"`
	RiskLevel        string   `json:"riskLevel"`
}

// Client calls DeepSeek Official API (v4.1 deepseek-flash / deepseek-v4-pro) or any OpenAI-compatible endpoint.
// Supports thread-safe hot-reloading of BaseURL / APIKey / Model from the WebUI settings page.
type Client struct {
	mu         sync.RWMutex
	baseURL    string
	apiKey     string
	model      string
	agentModel string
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

// UpdateConfig atomically swaps the active AI endpoint & models at runtime (zero restart required).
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
	c.mu.Lock()
	c.baseURL = bu
	c.apiKey = strings.TrimSpace(apiKey)
	c.model = m
	c.agentModel = am
	c.mu.Unlock()
}

func (c *Client) snapshot() (baseURL, apiKey, model, agentModel string) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.baseURL, c.apiKey, c.model, c.agentModel
}

func (c *Client) Configured() bool {
	_, apiKey, _, _ := c.snapshot()
	return apiKey != "" && !strings.HasPrefix(apiKey, "sk-your-")
}

func (c *Client) ModelName() string {
	_, _, model, _ := c.snapshot()
	return model
}

func (c *Client) AgentModelName() string {
	_, _, _, agentModel := c.snapshot()
	return agentModel
}

func (c *Client) BaseURL() string {
	baseURL, _, _, _ := c.snapshot()
	return baseURL
}

func buildCompletionsURL(baseURL string) string {
	bu := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if strings.HasSuffix(bu, "/chat/completions") {
		return bu
	}
	return bu + "/chat/completions"
}

func buildModelsURL(baseURL string) string {
	bu := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	bu = strings.TrimSuffix(bu, "/chat/completions")
	return bu + "/models"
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

// Complete sends a chat completion request with automatic retry on transient failures.
func (c *Client) Complete(ctx context.Context, model string, messages []Message, tools []map[string]any, jsonMode bool) (Message, error) {
	baseURL, apiKey, defaultModel, _ := c.snapshot()
	if apiKey == "" || strings.HasPrefix(apiKey, "sk-your-") {
		return Message{}, errors.New("未配置 AI API Key（请前往「AI 模型设置」页面配置 AI 源与密钥）")
	}
	if strings.TrimSpace(model) == "" {
		model = defaultModel
	}
	return c.completeWithEndpoint(ctx, baseURL, apiKey, model, messages, tools, jsonMode)
}

// TestConnection verifies an arbitrary OpenAI-compatible endpoint & model with a minimal prompt.
func (c *Client) TestConnection(ctx context.Context, baseURL, apiKey, model string) (string, int64, error) {
	if strings.TrimSpace(baseURL) == "" || strings.TrimSpace(apiKey) == "" || strings.TrimSpace(model) == "" {
		return "", 0, errors.New("请填写完整的 Base URL、API Key 和模型名称")
	}
	testCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	start := time.Now()
	msg, err := c.completeWithEndpoint(testCtx, baseURL, apiKey, model, []Message{
		{Role: "user", Content: "Reply with OK only."},
	}, nil, false)
	elapsed := time.Since(start).Milliseconds()
	if err != nil {
		return "", elapsed, err
	}
	return strings.TrimSpace(msg.Content), elapsed, nil
}

// FetchModels queries GET <baseURL>/models on an OpenAI-compatible provider and returns sorted model IDs.
func (c *Client) FetchModels(ctx context.Context, baseURL, apiKey string) ([]string, error) {
	if strings.TrimSpace(baseURL) == "" || strings.TrimSpace(apiKey) == "" {
		return nil, errors.New("请先填写 Base URL 与 API Key")
	}
	reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, buildModelsURL(baseURL), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(apiKey))
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("拉取模型列表失败: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("拉取模型失败 (HTTP %d): %s", resp.StatusCode, truncate(string(body), 200))
	}
	var parsed struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("解析模型列表失败: %w", err)
	}
	seen := make(map[string]bool, len(parsed.Data))
	models := make([]string, 0, len(parsed.Data))
	for _, item := range parsed.Data {
		id := strings.TrimSpace(item.ID)
		if id != "" && !seen[id] {
			seen[id] = true
			models = append(models, id)
		}
	}
	sort.Strings(models)
	return models, nil
}

func (c *Client) completeWithEndpoint(ctx context.Context, baseURL, apiKey, model string, messages []Message, tools []map[string]any, jsonMode bool) (Message, error) {
	temp := 0.2
	reqBody := chatCompletionReq{
		Model:       model,
		Messages:    messages,
		Tools:       tools,
		Temperature: &temp,
	}
	if strings.Contains(strings.ToLower(baseURL), "deepseek.com") && strings.HasPrefix(strings.ToLower(model), "deepseek-") {
		reqBody.ReasoningEffort = "low"
	}
	if jsonMode {
		reqBody.ResponseFormat = map[string]any{"type": "json_object"}
	}

	payload, err := json.Marshal(reqBody)
	if err != nil {
		return Message{}, err
	}

	endpointURL := buildCompletionsURL(baseURL)
	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if ctx.Err() != nil {
			return Message{}, ctx.Err()
		}
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return Message{}, ctx.Err()
			case <-time.After(time.Duration(attempt) * 1200 * time.Millisecond):
			}
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpointURL, bytes.NewReader(payload))
		if err != nil {
			return Message{}, err
		}
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(apiKey))
		req.Header.Set("Content-Type", "application/json")

		resp, err := c.httpClient.Do(req)
		if err != nil {
			lastErr = fmt.Errorf("LLM 请求失败: %w", err)
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
		_ = resp.Body.Close()

		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			return Message{}, fmt.Errorf("AI API 鉴权失败 (HTTP %d)，请检查 API Key", resp.StatusCode)
		}
		if resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests {
			lastErr = fmt.Errorf("LLM 服务端暂时不可用 (HTTP %d): %s", resp.StatusCode, truncate(string(body), 200))
			continue
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return Message{}, fmt.Errorf("LLM 接口错误 (HTTP %d): %s", resp.StatusCode, truncate(string(body), 300))
		}

		var parsed chatCompletionResp
		if err := json.Unmarshal(body, &parsed); err != nil {
			lastErr = fmt.Errorf("解析 LLM 响应失败: %w", err)
			continue
		}
		if parsed.Error != nil {
			return Message{}, fmt.Errorf("LLM 错误: %s", parsed.Error.Message)
		}
		if len(parsed.Choices) == 0 {
			return Message{}, errors.New("LLM 返回空结果")
		}
		return parsed.Choices[0].Message, nil
	}
	return Message{}, lastErr
}

// Chat answers general Linux / server ops questions using RAG context.
func (c *Client) Chat(ctx context.Context, userQuery string) (string, error) {
	sys := "你是灵枢智能运维助手（Linshu-Ops），专注 Linux 服务器状态巡检、项目日志排错与轻量自动化运维。请用简洁清晰的中文回答，给出可执行、安全的排查步骤。"
	if c.rag != nil {
		if kb := c.rag.Read(); kb != "" {
			sys += "\n\n运维知识库参考：\n" + kb
		}
	}
	msg, err := c.Complete(ctx, c.ModelName(), []Message{
		{Role: "system", Content: sys},
		{Role: "user", Content: truncate(userQuery, 12000)},
	}, nil, false)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(msg.Content), nil
}

// AnalyzeLog asks DeepSeek to inspect project/service logs and return strict JSON.
func (c *Client) AnalyzeLog(ctx context.Context, component, logContent string) (LogAnalysis, string, error) {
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
	msg, err := c.Complete(ctx, c.ModelName(), []Message{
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
	msg, err := c.Complete(ctx, c.ModelName(), []Message{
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
