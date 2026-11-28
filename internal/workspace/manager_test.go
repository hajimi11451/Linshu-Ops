package workspace

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkspaceIsolationAndNoteSecurity(t *testing.T) {
	tmp := t.TempDir()
	mgr := NewManager(tmp, nil)

	wsA, err := mgr.EnsureWorkspace(1, "192.168.5.12", map[string]any{"os": "Ubuntu 22.04"})
	if err != nil {
		t.Fatalf("EnsureWorkspace A: %v", err)
	}
	wsB, err := mgr.EnsureWorkspace(1, "186.244.238.93:9178", map[string]any{"os": "Debian 12"})
	if err != nil {
		t.Fatalf("EnsureWorkspace B: %v", err)
	}
	if wsA == wsB {
		t.Fatalf("expected distinct workspace dirs, both got %s", wsA)
	}

	// Ensure AGENTS.md exists and is scoped to its server
	bA, err := os.ReadFile(filepath.Join(wsA, "AGENTS.md"))
	if err != nil || !strings.Contains(string(bA), "192.168.5.12") || strings.Contains(string(bA), "186.244.238.93") {
		t.Fatalf("AGENTS.md A isolation check failed: err=%v", err)
	}

	// Save note in A, verify invisible in B
	if _, err := mgr.SaveNote(wsA, "nginx-502", "# Nginx 502 root cause"); err != nil {
		t.Fatalf("SaveNote A: %v", err)
	}
	notesA, _ := mgr.ListNotes(wsA)
	notesB, _ := mgr.ListNotes(wsB)
	if len(notesA) != 1 || len(notesB) != 0 {
		t.Fatalf("note isolation failed: A=%d B=%d", len(notesA), len(notesB))
	}

	// Path traversal MUST fail
	for _, bad := range []string{"../AGENTS.md", "../../etc/passwd", "sub/file.md", `..\secret.md`} {
		if _, err := mgr.SaveNote(wsA, bad, "hack"); err == nil {
			t.Errorf("expected path traversal rejection for %q", bad)
		}
	}
}
