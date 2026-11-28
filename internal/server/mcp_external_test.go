package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/hajimi11451/Linshu-Ops/internal/store"
)

func TestExternalReadOnlyMCP(t *testing.T) {
	srv := newTestServer(t)
	srv.cfg.ExternalMCPToken = "ext-readonly-token-123"
	srv.cfg.ExternalMCPUser = "xiangyu"
	h := srv.Handler()

	// Seed user + 1 monitored server + 1 alert + 1 server note
	u := &store.User{Username: "xiangyu", PasswordHash: "x"}
	if err := srv.store.CreateUser(u); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	_ = srv.store.UpsertConfig(&store.ComponentConfig{
		UserID:      u.ID,
		ServerIP:    "127.0.0.1",
		Username:    "xiangyu",
		Password:    "secret-must-never-leak",
		Component:   "系统监控",
		ConfigKey:   store.ConfigKeySystemMonitor,
		ConfigValue: `{"cpuEnabled":true}`,
		IsVerified:  1,
		IsEnabled:   1,
	})
	if err := srv.store.SetServerAlias(u.ID, "127.0.0.1", "HomeNAS 树莓派"); err != nil {
		t.Fatalf("SetServerAlias: %v", err)
	}
	wsDir, _ := srv.workspace.EnsureWorkspace(u.ID, "127.0.0.1", nil)
	_, _ = srv.workspace.SaveNote(wsDir, "check.md", "all healthy")

	// 1. Unauthorized rejected
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader([]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", rec.Code)
	}

	callExt := func(method string, params any, useQueryToken bool) map[string]any {
		body, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0",
			"id":      1,
			"method":  method,
			"params":  params,
		})
		path := "/mcp"
		if useQueryToken {
			path = "/mcp?token=ext-readonly-token-123"
		}
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
		if !useQueryToken {
			req.Header.Set("Authorization", "Bearer ext-readonly-token-123")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("MCP %s HTTP %d: %s", method, w.Code, w.Body.String())
		}
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return out
	}

	// 2. Initialize & tools/list via Bearer header
	initRes := callExt("initialize", map[string]any{"protocolVersion": "2025-03-26"}, false)
	if initRes["result"] == nil {
		t.Fatalf("unexpected init result: %+v", initRes)
	}
	listRes := callExt("tools/list", nil, true)
	rawList, _ := json.Marshal(listRes)
	if !bytes.Contains(rawList, []byte("linshu_overview")) || !bytes.Contains(rawList, []byte("linshu_diagnose_log")) {
		t.Fatalf("missing expected external tools: %s", string(rawList))
	}

	// 3. Call linshu_overview and verify credentials NEVER leak
	ov := callExt("tools/call", map[string]any{"name": "linshu_overview", "arguments": map[string]any{}}, false)
	rawOv, _ := json.Marshal(ov)
	if !bytes.Contains(rawOv, []byte("127.0.0.1")) || !bytes.Contains(rawOv, []byte("HomeNAS 树莓派")) {
		t.Fatalf("overview missing server 127.0.0.1 or alias: %s", string(rawOv))
	}
	if bytes.Contains(rawOv, []byte("secret-must-never-leak")) {
		t.Fatalf("SSH password leaked in external MCP overview!")
	}

	// 4. Call linshu_server_notes using server ALIAS instead of raw IP
	notesRes := callExt("tools/call", map[string]any{
		"name":      "linshu_server_notes",
		"arguments": map[string]any{"server_ip": "homenas", "filename": "check.md"},
	}, true)
	rawNotes, _ := json.Marshal(notesRes)
	if !bytes.Contains(rawNotes, []byte("all healthy")) || !bytes.Contains(rawNotes, []byte("HomeNAS 树莓派")) {
		t.Fatalf("expected note content resolved by alias, got %s", string(rawNotes))
	}
}
