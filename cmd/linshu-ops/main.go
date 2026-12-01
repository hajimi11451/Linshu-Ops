package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/hajimi11451/Linshu-Ops/internal/agent"
	"github.com/hajimi11451/Linshu-Ops/internal/config"
	"github.com/hajimi11451/Linshu-Ops/internal/crypto"
	"github.com/hajimi11451/Linshu-Ops/internal/diagnosis"
	"github.com/hajimi11451/Linshu-Ops/internal/llm"
	"github.com/hajimi11451/Linshu-Ops/internal/monitor"
	"github.com/hajimi11451/Linshu-Ops/internal/notify"
	"github.com/hajimi11451/Linshu-Ops/internal/opencode"
	"github.com/hajimi11451/Linshu-Ops/internal/server"
	"github.com/hajimi11451/Linshu-Ops/internal/store"
	"github.com/hajimi11451/Linshu-Ops/internal/workspace"
	"github.com/hajimi11451/Linshu-Ops/web"
)

var version = "v2.1.0"

func main() {
	cfg := config.Load()
	initLogger(cfg.LogLevel)

	cipher, err := crypto.NewCipher(cfg.EncryptionKey)
	if err != nil {
		slog.Error("init encryption cipher failed", "err", err)
		os.Exit(1)
	}

	st, err := store.Open(cfg.DBPath, cipher)
	if err != nil {
		slog.Error("open sqlite store failed", "err", err)
		os.Exit(1)
	}
	defer st.Close()

	jwtMgr := crypto.NewJWTManager(cfg.JWTSecret, cfg.JWTTTL)
	ragStore := llm.NewRAGStore(cfg.RAGFilePath)

	// Load active AI providers for diagnosis & ops-assistant roles from SQLite (auto-seeding from .env on first upgrade)
	diagAI, agentAI, err := st.EnsureDefaultAIProvider(cfg.LLMBaseURL, cfg.LLMAPIKey, cfg.LLMModel, cfg.LLMAgentModel)
	if err == nil {
		if agentAI != nil {
			cfg.LLMBaseURL = agentAI.BaseURL
			if agentAI.APIKey != "" {
				cfg.LLMAPIKey = agentAI.APIKey
			}
			if agentAI.AgentModel != "" {
				cfg.LLMAgentModel = agentAI.AgentModel
			} else if agentAI.Model != "" {
				cfg.LLMAgentModel = agentAI.Model
			}
		}
		if diagAI != nil && diagAI.Model != "" {
			cfg.LLMModel = diagAI.Model
		}
	}

	llmClient := llm.NewClient(cfg.LLMBaseURL, cfg.LLMAPIKey, cfg.LLMModel, cfg.LLMAgentModel, cfg.LLMTimeout, ragStore)
	if diagAI != nil {
		llmClient.UpdateDiagnosisEndpoint(llm.EndpointConfig{
			APIType: diagAI.APIType,
			BaseURL: diagAI.BaseURL,
			APIKey:  diagAI.APIKey,
			Model:   diagAI.Model,
		})
	}
	if agentAI != nil {
		m := agentAI.AgentModel
		if m == "" {
			m = agentAI.Model
		}
		llmClient.UpdateAgentEndpoint(llm.EndpointConfig{
			APIType: agentAI.APIType,
			BaseURL: agentAI.BaseURL,
			APIKey:  agentAI.APIKey,
			Model:   m,
		})
	}

	monSvc := monitor.NewService(st, cfg.MonitorInterval, cfg.MonitorConcurrency, cfg.MonitorHistoryPoints)
	diagSvc := diagnosis.NewService(st, llmClient, monSvc, cfg.DiagnosisInterval, cfg.DiagnosisConcurrency)
	orch := agent.NewOrchestrator(llmClient, monSvc, diagSvc)
	noti := notify.NewNotifier(cfg, st)

	wsMgr := workspace.NewManager(cfg.OpenCodeDataDir, st)
	ocMgr := opencode.NewManager(cfg)
	mcpGw := opencode.NewMCPGateway(ocMgr.MCPToken(), st, monSvc, diagSvc, wsMgr)
	ocRuntime := opencode.NewRuntime(ocMgr, mcpGw, st, monSvc, wsMgr)

	slog.Info("starting Linshu-Ops",
		"version", version,
		"addr", fmt.Sprintf("%s:%d", cfg.ServerHost, cfg.ServerPort),
		"db", cfg.DBPath,
		"llmModel", cfg.LLMModel,
		"llmConfigured", cfg.LLMAPIKey != "",
		"opencodeAvailable", ocMgr.Available(),
		"defaultRuntime", cfg.OpenCodeDefaultMode,
		"defaultApproval", cfg.DefaultApprovalMode,
	)

	rootCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	monSvc.Start(rootCtx)
	diagSvc.Start(rootCtx)
	noti.Start(rootCtx)
	ocMgr.StartReaper(rootCtx)

	srv := server.New(cfg, version, st, jwtMgr, llmClient, monSvc, diagSvc, orch, noti, wsMgr, ocRuntime, web.DistFS())
	httpServer := &http.Server{
		Addr:              fmt.Sprintf("%s:%d", cfg.ServerHost, cfg.ServerPort),
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Error("http server listen failed", "err", err)
			stop()
		}
	}()

	slog.Info("Linshu-Ops is ready", "url", fmt.Sprintf("http://%s:%d", cfg.ServerHost, cfg.ServerPort))

	<-rootCtx.Done()
	slog.Info("shutting down Linshu-Ops gracefully...")
	ocMgr.Stop()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	_ = httpServer.Shutdown(shutdownCtx)
}

func initLogger(level string) {
	lvl := slog.LevelInfo
	switch level {
	case "debug":
		lvl = slog.LevelDebug
	case "warn":
		lvl = slog.LevelWarn
	case "error":
		lvl = slog.LevelError
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: lvl})))
}
