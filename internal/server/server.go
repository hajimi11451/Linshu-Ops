package server

import (
	"context"
	"encoding/json"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"strings"
	"sync"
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

type ctxKey string

const userCtxKey ctxKey = "auth_user"

type AuthUser struct {
	UserID   int64
	Username string
}

// Server ties all HTTP routes, WebSocket handler, internal MCP gateway, JWT auth middleware, and embedded SPA together.
type Server struct {
	cfg         *config.Config
	version     string
	store       *store.Store
	jwt         *crypto.JWTManager
	llm         *llm.Client
	monitor     *monitor.Service
	diagnosis   *diagnosis.Service
	agent       *agent.Orchestrator
	notifier    *notify.Notifier
	workspace   *workspace.Manager
	opencode    *opencode.Runtime
	staticFS    fs.FS
	mux         *http.ServeMux
	serverLocks sync.Map // "userId:serverIp" -> *sync.Mutex (per-server single-writer execution lock)
}

func New(
	cfg *config.Config,
	version string,
	st *store.Store,
	jwtMgr *crypto.JWTManager,
	llmClient *llm.Client,
	mon *monitor.Service,
	diag *diagnosis.Service,
	orch *agent.Orchestrator,
	noti *notify.Notifier,
	wsMgr *workspace.Manager,
	ocRuntime *opencode.Runtime,
	staticFS fs.FS,
) *Server {
	s := &Server{
		cfg:       cfg,
		version:   version,
		store:     st,
		jwt:       jwtMgr,
		llm:       llmClient,
		monitor:   mon,
		diagnosis: diag,
		agent:     orch,
		notifier:  noti,
		workspace: wsMgr,
		opencode:  ocRuntime,
		staticFS:  staticFS,
		mux:       http.NewServeMux(),
	}
	s.registerRoutes()
	return s
}

func (s *Server) serverLock(key string) *sync.Mutex {
	v, _ := s.serverLocks.LoadOrStore(key, &sync.Mutex{})
	return v.(*sync.Mutex)
}

func (s *Server) Handler() http.Handler {
	return s.corsAndLogMiddleware(s.mux)
}

func (s *Server) registerRoutes() {
	// Internal localhost-only MCP gateway (protected by per-boot Bearer token + loopback check)
	if s.opencode != nil && s.opencode.Gateway() != nil {
		s.mux.Handle("/internal/mcp", s.opencode.Gateway())
	}

	// External read-only Streamable-HTTP MCP server for external AIs (Antigravity / 小小诺 / Claude / Cursor)
	s.mux.HandleFunc("/mcp", s.handleExternalMCP)

	// Public endpoints
	s.mux.HandleFunc("GET /api/health", s.handleHealth)
	s.mux.HandleFunc("POST /user/register", s.handleRegister)
	s.mux.HandleFunc("POST /user/login", s.handleLogin)
	s.mux.HandleFunc("POST /user/logout", s.handleLogout)

	// Authenticated REST APIs
	s.mux.Handle("GET /user/current", s.requireAuth(http.HandlerFunc(s.handleCurrentUser)))

	s.mux.Handle("GET /api/system/dashboard", s.requireAuth(http.HandlerFunc(s.handleDashboard)))

	// Isolated per-server ops sessions, OpenCode status & notes
	s.mux.Handle("GET /api/ops/status", s.requireAuth(http.HandlerFunc(s.handleOpsStatus)))
	s.mux.Handle("POST /api/ops/opencode/stop", s.requireAuth(http.HandlerFunc(s.handleStopOpenCode)))
	s.mux.Handle("GET /api/ops/sessions", s.requireAuth(http.HandlerFunc(s.handleListOpsSessions)))
	s.mux.Handle("POST /api/ops/sessions", s.requireAuth(http.HandlerFunc(s.handleCreateOpsSession)))
	s.mux.Handle("GET /api/ops/sessions/{id}/messages", s.requireAuth(http.HandlerFunc(s.handleGetOpsSessionMessages)))
	s.mux.Handle("POST /api/ops/sessions/{id}/settings", s.requireAuth(http.HandlerFunc(s.handleUpdateOpsSessionSettings)))
	s.mux.Handle("DELETE /api/ops/sessions/{id}", s.requireAuth(http.HandlerFunc(s.handleDeleteOpsSession)))
	s.mux.Handle("GET /api/ops/notes", s.requireAuth(http.HandlerFunc(s.handleGetOpsNotes)))
	s.mux.Handle("POST /api/ops/notes", s.requireAuth(http.HandlerFunc(s.handleSaveOpsNote)))

	s.mux.Handle("GET /diagnosis/logPath", s.requireAuth(http.HandlerFunc(s.handleDiscoverLogPath)))
	s.mux.Handle("POST /diagnosis/config/add", s.requireAuth(http.HandlerFunc(s.handleAddConfig)))
	s.mux.Handle("GET /diagnosis/config/list", s.requireAuth(http.HandlerFunc(s.handleListConfigs)))
	s.mux.Handle("POST /diagnosis/config/delete", s.requireAuth(http.HandlerFunc(s.handleDeleteConfig)))
	s.mux.Handle("POST /diagnosis/config/status", s.requireAuth(http.HandlerFunc(s.handleUpdateConfigStatus)))
	s.mux.Handle("POST /diagnosis/server-monitor/add", s.requireAuth(http.HandlerFunc(s.handleAddServerMonitor)))
	s.mux.Handle("POST /diagnosis/server-monitor/stop", s.requireAuth(http.HandlerFunc(s.handleStopServerMonitor)))
	s.mux.Handle("POST /diagnosis/server-monitor/resume", s.requireAuth(http.HandlerFunc(s.handleResumeServerMonitor)))
	s.mux.Handle("POST /diagnosis/server-monitor/alias", s.requireAuth(http.HandlerFunc(s.handleSetServerAlias)))
	s.mux.Handle("GET /diagnosis/server-monitor/aliases", s.requireAuth(http.HandlerFunc(s.handleListServerAliases)))
	s.mux.Handle("POST /diagnosis/execute", s.requireAuth(http.HandlerFunc(s.handleExecuteDiagnosis)))
	s.mux.Handle("POST /diagnosis/logs/read", s.requireAuth(http.HandlerFunc(s.handleReadLogs)))
	s.mux.Handle("POST /diagnosis/ai/chat", s.requireAuth(http.HandlerFunc(s.handleAIChat)))
	s.mux.Handle("POST /diagnosis/ai/analyze", s.requireAuth(http.HandlerFunc(s.handleAIAnalyze)))
	s.mux.Handle("POST /diagnosis/server/connect", s.requireAuth(http.HandlerFunc(s.handleConnectServer)))

	s.mux.Handle("POST /info/selectAllInfo", s.requireAuth(http.HandlerFunc(s.handleSelectAllInfo)))
	s.mux.Handle("POST /info/selectInfo", s.requireAuth(http.HandlerFunc(s.handleSelectInfo)))
	s.mux.Handle("POST /info/insertProcess", s.requireAuth(http.HandlerFunc(s.handleInsertProcess)))
	s.mux.Handle("POST /info/selectAllProcess", s.requireAuth(http.HandlerFunc(s.handleSelectAllProcess)))
	s.mux.Handle("POST /info/selectProcess", s.requireAuth(http.HandlerFunc(s.handleSelectProcess)))
	s.mux.Handle("POST /info/deleteAllInfo", s.requireAuth(http.HandlerFunc(s.handleDeleteAllInfo)))
	s.mux.Handle("POST /info/deleteInfo", s.requireAuth(http.HandlerFunc(s.handleDeleteInfo)))
	s.mux.Handle("POST /info/deleteInfoByServerIp", s.requireAuth(http.HandlerFunc(s.handleDeleteInfoByServerIP)))

	s.mux.Handle("GET /api/alert/contact", s.requireAuth(http.HandlerFunc(s.handleGetAlertContact)))
	s.mux.Handle("POST /api/alert/contact", s.requireAuth(http.HandlerFunc(s.handleSaveAlertContact)))
	s.mux.Handle("POST /api/alert/test", s.requireAuth(http.HandlerFunc(s.handleSendAlertTest)))

	// AI provider & model settings (runtime hot-reload)
	s.mux.Handle("GET /api/settings/ai", s.requireAuth(http.HandlerFunc(s.handleGetAISettings)))
	s.mux.Handle("POST /api/settings/ai/providers", s.requireAuth(http.HandlerFunc(s.handleSaveAIProvider)))
	s.mux.Handle("POST /api/settings/ai/providers/{id}/activate", s.requireAuth(http.HandlerFunc(s.handleActivateAIProvider)))
	s.mux.Handle("DELETE /api/settings/ai/providers/{id}", s.requireAuth(http.HandlerFunc(s.handleDeleteAIProvider)))
	s.mux.Handle("POST /api/settings/ai/test", s.requireAuth(http.HandlerFunc(s.handleTestAIProvider)))
	s.mux.Handle("POST /api/settings/ai/models", s.requireAuth(http.HandlerFunc(s.handleFetchAIModels)))

	// WebSocket for Ops Assistant (authenticates via JWT cookie on upgrade)
	s.mux.HandleFunc("/ws/server/connect", s.handleOpsWebSocket)

	// Embedded Vue 3 SPA static assets & fallback (always public so login page loads!)
	s.mux.HandleFunc("/", s.handleSPA)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	payload := map[string]any{
		"status":         "ok",
		"version":        s.version,
		"llmConfigured":  s.llm.Configured(),
		"llmModel":       s.llm.ModelName(),
		"llmBaseUrl":     s.llm.BaseURL(),
		"oneBotEnabled":  s.notifier.OneBotConfigured(),
		"mailConfigured": s.notifier.MailConfigured(),
		"timestamp":      time.Now().Format(time.RFC3339),
	}
	if s.opencode != nil && s.opencode.Manager() != nil {
		payload["opencode"] = s.opencode.Manager().Status()
	}
	payload["externalMcpEnabled"] = s.cfg.ExternalMCPToken != ""
	writeJSON(w, http.StatusOK, payload)
}

func (s *Server) handleSPA(w http.ResponseWriter, r *http.Request) {
	if s.staticFS == nil {
		http.NotFound(w, r)
		return
	}
	cleanPath := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	if cleanPath == "" || cleanPath == "." {
		cleanPath = "index.html"
	}

	if f, err := s.staticFS.Open(cleanPath); err == nil {
		info, statErr := f.Stat()
		_ = f.Close()
		if statErr == nil && !info.IsDir() {
			if strings.HasPrefix(cleanPath, "assets/") {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			}
			http.FileServerFS(s.staticFS).ServeHTTP(w, r)
			return
		}
	}

	indexBytes, err := fs.ReadFile(s.staticFS, "index.html")
	if err != nil {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("Linshu-Ops v2 API server is running. Build frontend with `make build-front`."))
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(indexBytes)
}

func (s *Server) extractAuthUser(r *http.Request) *AuthUser {
	var tokenStr string
	if c, err := r.Cookie(s.cfg.JWTCookieName); err == nil && c.Value != "" {
		tokenStr = c.Value
	}
	if tokenStr == "" {
		authz := strings.TrimSpace(r.Header.Get("Authorization"))
		if strings.HasPrefix(strings.ToLower(authz), "bearer ") {
			tokenStr = strings.TrimSpace(authz[7:])
		}
	}
	if tokenStr == "" {
		return nil
	}
	claims, err := s.jwt.Parse(tokenStr)
	if err != nil {
		return nil
	}
	return &AuthUser{UserID: claims.UserID, Username: claims.Username}
}

func (s *Server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u := s.extractAuthUser(r)
		if u == nil {
			writeCodeErr(w, http.StatusUnauthorized, "未登录或登录已过期，请重新登录")
			return
		}
		ctx := context.WithValue(r.Context(), userCtxKey, u)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func authUserFromCtx(ctx context.Context) *AuthUser {
	u, _ := ctx.Value(userCtxKey).(*AuthUser)
	return u
}

func (s *Server) corsAndLogMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if origin := r.Header.Get("Origin"); origin != "" {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Credentials", "true")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		start := time.Now()
		next.ServeHTTP(w, r)
		if !strings.HasPrefix(r.URL.Path, "/assets/") && r.URL.Path != "/internal/mcp" {
			slog.Debug("http request", "method", r.Method, "path", r.URL.Path, "elapsed", time.Since(start).Round(time.Millisecond))
		}
	})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeOK(w http.ResponseWriter, data any, msg string) {
	resp := map[string]any{"code": 200, "data": data}
	if msg != "" {
		resp["msg"] = msg
	}
	writeJSON(w, http.StatusOK, resp)
}

func writeCodeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{
		"code": status,
		"msg":  msg,
		"data": nil,
	})
}

func decodeJSON(r *http.Request, dst any) error {
	defer r.Body.Close()
	return json.NewDecoder(http.MaxBytesReader(nil, r.Body, 2*1024*1024)).Decode(dst)
}
