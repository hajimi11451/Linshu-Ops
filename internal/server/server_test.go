package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/hajimi11451/Linshu-Ops/internal/agent"
	"github.com/hajimi11451/Linshu-Ops/internal/config"
	"github.com/hajimi11451/Linshu-Ops/internal/crypto"
	"github.com/hajimi11451/Linshu-Ops/internal/diagnosis"
	"github.com/hajimi11451/Linshu-Ops/internal/llm"
	"github.com/hajimi11451/Linshu-Ops/internal/monitor"
	"github.com/hajimi11451/Linshu-Ops/internal/notify"
	"github.com/hajimi11451/Linshu-Ops/internal/opencode"
	"github.com/hajimi11451/Linshu-Ops/internal/store"
	"github.com/hajimi11451/Linshu-Ops/internal/workspace"
)

func newTestServer(t *testing.T) *Server {
	t.Helper()
	cfg := &config.Config{
		JWTSecret:           "unit-test-jwt-secret-key-32-bytes",
		JWTTTL:              time.Hour,
		JWTCookieName:       "linshu_token",
		EncryptionKey:       "unit-test-enc-secret-key-32-bytes",
		LLMBaseURL:          "https://api.deepseek.com",
		LLMModel:            "deepseek-flash",
		LLMAgentModel:       "deepseek-flash",
		MonitorInterval:     30 * time.Second,
		MonitorConcurrency:  2,
		AlertCooldown:       30 * time.Minute,
		OpenCodeDataDir:     t.TempDir(),
		OpenCodeDefaultMode: "native",
		DefaultApprovalMode: "manual",
	}
	cipher, err := crypto.NewCipher(cfg.EncryptionKey)
	if err != nil {
		t.Fatalf("NewCipher: %v", err)
	}
	st, err := store.Open(":memory:", cipher)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	jwtMgr := crypto.NewJWTManager(cfg.JWTSecret, cfg.JWTTTL)
	llmClient := llm.NewClient(cfg.LLMBaseURL, "", cfg.LLMModel, cfg.LLMAgentModel, 10*time.Second, nil)
	mon := monitor.NewService(st, cfg.MonitorInterval, 2, 100)
	diag := diagnosis.NewService(st, llmClient, mon, 5*time.Minute, 2)
	orch := agent.NewOrchestrator(llmClient, mon, diag)
	noti := notify.NewNotifier(cfg, st)
	wsMgr := workspace.NewManager(cfg.OpenCodeDataDir, st)
	ocMgr := opencode.NewManager(cfg)
	mcpGw := opencode.NewMCPGateway(ocMgr.MCPToken(), st, mon, diag, wsMgr)
	ocRt := opencode.NewRuntime(ocMgr, mcpGw, st, mon, wsMgr)
	return New(cfg, "test", st, jwtMgr, llmClient, mon, diag, orch, noti, wsMgr, ocRt, nil)
}

func TestAuthAndCoreEndpoints(t *testing.T) {
	srv := newTestServer(t)
	h := srv.Handler()

	// 1. Public health check
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/health", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/health status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 2. Unauthenticated dashboard returns 401
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/system/dashboard", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated dashboard, got %d", rec.Code)
	}

	// 3. Register
	regBody, _ := json.Marshal(map[string]string{
		"username": "xiangyu",
		"password": "Password123",
		"email":    "ops@example.com",
	})
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/user/register", bytes.NewReader(regBody)))
	if rec.Code != http.StatusOK {
		t.Fatalf("register failed status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 4. Login and capture JWT cookie
	loginBody, _ := json.Marshal(map[string]string{
		"username": "xiangyu",
		"password": "Password123",
	})
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/user/login", bytes.NewReader(loginBody)))
	if rec.Code != http.StatusOK {
		t.Fatalf("login failed status=%d body=%s", rec.Code, rec.Body.String())
	}
	cookies := rec.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatalf("expected jwt cookie on login")
	}
	authCookie := cookies[0]

	// 5. Authenticated /api/system/dashboard
	req := httptest.NewRequest(http.MethodGet, "/api/system/dashboard", nil)
	req.AddCookie(authCookie)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("dashboard failed status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 6. Save & read alert contact (email + QQ + webhook)
	alertBody, _ := json.Marshal(map[string]string{
		"email":      "ops@example.com",
		"qqTarget":   "1251739657",
		"webhookUrl": "https://example.com/hook",
	})
	req = httptest.NewRequest(http.MethodPost, "/api/alert/contact", bytes.NewReader(alertBody))
	req.AddCookie(authCookie)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("save alert contact status=%d body=%s", rec.Code, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodGet, "/api/alert/contact", nil)
	req.AddCookie(authCookie)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte("1251739657")) {
		t.Fatalf("get alert contact failed status=%d body=%s", rec.Code, rec.Body.String())
	}
}
