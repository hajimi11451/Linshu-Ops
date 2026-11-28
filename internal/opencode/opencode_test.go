package opencode

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/hajimi11451/Linshu-Ops/internal/crypto"
	"github.com/hajimi11451/Linshu-Ops/internal/store"
	"github.com/hajimi11451/Linshu-Ops/internal/workspace"
)

func TestMCPGatewayAuthAndIsolation(t *testing.T) {
	c, _ := crypto.NewCipher("test-enc-key-opencode-mcp-32bytes!")
	st, err := store.Open(":memory:", c)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer st.Close()

	tmp := t.TempDir()
	ws := workspace.NewManager(tmp, st)
	wsA, _ := ws.EnsureWorkspace(1, "192.168.5.12", nil)
	wsB, _ := ws.EnsureWorkspace(1, "186.244.238.93:9178", nil)

	gw := NewMCPGateway("secret-mcp-token", st, nil, nil, ws)
	gw.BindRun("ses_A", &BoundRun{
		SessionDBID:  10,
		UserID:       1,
		ServerIP:     "192.168.5.12",
		WorkspaceDir: wsA,
		ApprovalMode: store.ApprovalManual,
	})
	gw.BindRun("ses_B", &BoundRun{
		SessionDBID:  11,
		UserID:       1,
		ServerIP:     "186.244.238.93:9178",
		WorkspaceDir: wsB,
		ApprovalMode: store.ApprovalAuto,
	})

	// 1. Unauthorized rejected
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/internal/mcp", bytes.NewReader([]byte(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)))
	req.RemoteAddr = "127.0.0.1:54321"
	gw.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", rec.Code)
	}

	// 2. Save note via ses_A, confirm invisible from ses_B
	callRPC := func(sessionID, tool string, args map[string]any) map[string]any {
		body, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0",
			"id":      2,
			"method":  "tools/call",
			"params": map[string]any{
				"name":      tool,
				"arguments": args,
				"_meta":     map[string]any{"ai.opencode/sessionID": sessionID},
			},
		})
		r := httptest.NewRequest(http.MethodPost, "/internal/mcp", bytes.NewReader(body))
		r.RemoteAddr = "127.0.0.1:54321"
		r.Header.Set("Authorization", "Bearer secret-mcp-token")
		w := httptest.NewRecorder()
		gw.ServeHTTP(w, r)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return out
	}

	callRPC("ses_A", "linshu_save_note", map[string]any{"filename": "srvA-only", "content": "secret-A"})
	resB := callRPC("ses_B", "linshu_list_notes", map[string]any{})
	rawB, _ := json.Marshal(resB)
	if bytes.Contains(rawB, []byte("srvA-only")) {
		t.Fatalf("cross-server note leakage detected: %s", string(rawB))
	}

	// 3. Medium risk command in manual mode (ses_A) MUST pause for approval
	resManual := callRPC("ses_A", "linshu_exec", map[string]any{"command": "docker restart nginx", "reason": "reload"})
	rawM, _ := json.Marshal(resManual)
	if !bytes.Contains(rawM, []byte("APPROVAL_REQUIRED")) {
		t.Fatalf("expected APPROVAL_REQUIRED in manual mode, got %s", string(rawM))
	}
	if gw.getRun("ses_A").PendingApproval() == nil {
		t.Fatalf("expected PendingApproval to be set on BoundRun")
	}

	// 4. High/catastrophic command EVEN in auto mode (ses_B) MUST STILL pause for approval!
	resCatastrophic := callRPC("ses_B", "linshu_exec", map[string]any{"command": "rm -rf /"})
	rawC, _ := json.Marshal(resCatastrophic)
	if !bytes.Contains(rawC, []byte("APPROVAL_REQUIRED")) {
		t.Fatalf("expected catastrophic command to require approval even in auto mode, got %s", string(rawC))
	}
}
