package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestResolveRequestURLChatboxRules(t *testing.T) {
	cases := []struct {
		apiType, baseURL, model, want string
	}{
		{"openai", "https://api.deepseek.com", "deepseek-flash", "https://api.deepseek.com/chat/completions"},
		{"openai", "https://api.lumeosapi.com", "gpt-4o-mini", "https://api.lumeosapi.com/v1/chat/completions"},
		{"openai", "https://api.lumeosapi.com/v1", "gpt-4o-mini", "https://api.lumeosapi.com/v1/chat/completions"},
		{"openai", "https://custom.example/raw/endpoint#", "m", "https://custom.example/raw/endpoint"},
		{"anthropic", "https://api.anthropic.com", "claude-sonnet-4", "https://api.anthropic.com/v1/messages"},
		{"anthropic", "https://relay.example/v1", "claude-sonnet-4", "https://relay.example/v1/messages"},
		{"gemini", "https://generativelanguage.googleapis.com", "gemini-2.5-flash", "https://generativelanguage.googleapis.com/v1beta/models/gemini-2.5-flash:generateContent"},
	}
	for _, tc := range cases {
		if got := ResolveRequestURL(tc.apiType, tc.baseURL, tc.model); got != tc.want {
			t.Fatalf("ResolveRequestURL(%q,%q,%q) = %q, want %q", tc.apiType, tc.baseURL, tc.model, got, tc.want)
		}
	}
}

func TestMultiProtocolAnalyzeLogAndJSONFallback(t *testing.T) {
	// 1. OpenAI relay that rejects response_format=json_object with 400 -> must auto-retry without it!
	var openaiHits int32
	srvOpenAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&openaiHits, 1)
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if _, hasRF := body["response_format"]; hasRF {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"response_format not supported"}}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]any{"role": "assistant", "content": "```json\n{\"component\":\"Nginx\",\"errorSummary\":\"502\",\"analysisResult\":\"upstream down\",\"suggestedActions\":[\"restart\"],\"riskLevel\":\"高\"}\n```"}},
			},
		})
	}))
	defer srvOpenAI.Close()

	client := NewClient(srvOpenAI.URL, "sk-test-123", "relay-model", "relay-model", 5*time.Second, nil)
	res, _, err := client.AnalyzeLog(context.Background(), "Nginx", "[error] 502 bad gateway")
	if err != nil {
		t.Fatalf("OpenAI json_object fallback failed: %v", err)
	}
	if res.RiskLevel != "高" || atomic.LoadInt32(&openaiHits) != 2 {
		t.Fatalf("expected retry=2 & risk=高, got hits=%d res=%+v", openaiHits, res)
	}

	// 2. Anthropic native /v1/messages
	srvClaude := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/v1/messages") || r.Header.Get("x-api-key") != "sk-ant-test" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"content": []map[string]any{
				{"type": "text", "text": `{"component":"SSH","errorSummary":"爆破","analysisResult":"多次失败","suggestedActions":["换端口"],"riskLevel":"中"}`},
			},
		})
	}))
	defer srvClaude.Close()

	resC, _, err := client.AnalyzeLogWith(context.Background(), EndpointConfig{
		APIType: "anthropic", BaseURL: srvClaude.URL, APIKey: "sk-ant-test", Model: "claude-sonnet-4",
	}, "SSH", "Failed password for root")
	if err != nil || resC.RiskLevel != "中" {
		t.Fatalf("Anthropic AnalyzeLogWith failed: err=%v res=%+v", err, resC)
	}

	// 3. Gemini native :generateContent
	srvGemini := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.Path, ":generateContent") || r.Header.Get("x-goog-api-key") != "AIzaTest" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"candidates": []map[string]any{
				{"content": map[string]any{"parts": []map[string]any{
					{"text": `{"component":"MySQL","errorSummary":"OOM","analysisResult":"内存不足","suggestedActions":["限内存"],"riskLevel":"高"}`},
				}}},
			},
		})
	}))
	defer srvGemini.Close()

	resG, _, err := client.AnalyzeLogWith(context.Background(), EndpointConfig{
		APIType: "gemini", BaseURL: srvGemini.URL, APIKey: "AIzaTest", Model: "gemini-2.5-flash",
	}, "MySQL", "Out of memory: Killed process mysqld")
	if err != nil || resG.RiskLevel != "高" {
		t.Fatalf("Gemini AnalyzeLogWith failed: err=%v res=%+v", err, resG)
	}
}
