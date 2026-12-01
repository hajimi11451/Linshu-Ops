package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestAnalyzeLogMockDeepSeek(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			t.Errorf("unexpected path: %s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer sk-test-key" {
			t.Errorf("missing auth header")
		}
		var req chatCompletionReq
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Model != "deepseek-flash" {
			t.Errorf("expected deepseek-flash, got %s", req.Model)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"choices": [{
				"message": {
					"role": "assistant",
					"content": "{\"component\":\"nginx\",\"errorSummary\":\"上游连接超时\",\"analysisResult\":\"后端端口 8080 无响应\",\"suggestedActions\":[\"检查后端进程\",\"查看端口监听\"],\"riskLevel\":\"高\"}"
				}
			}]
		}`))
	}))
	defer srv.Close()

	client := NewClient(srv.URL, "sk-test-key", "deepseek-flash", "deepseek-flash", 5*time.Second, nil)
	res, _, err := client.AnalyzeLog(context.Background(), "nginx", "upstream timed out (110: Connection timed out)")
	if err != nil {
		t.Fatalf("AnalyzeLog failed: %v", err)
	}
	if res.RiskLevel != "高" || res.ErrorSummary != "上游连接超时" || len(res.SuggestedActions) != 2 {
		t.Fatalf("unexpected analysis result: %+v", res)
	}
}

func TestExtractJSON(t *testing.T) {
	in := "```json\n{\"intent\":\"execute\"}\n```"
	if got := ExtractJSON(in); got != `{"intent":"execute"}` {
		t.Fatalf("unexpected ExtractJSON: %q", got)
	}
}
