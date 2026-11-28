package diagnosis

import (
	"strings"
	"testing"
)

func TestBuildLogReadCommand(t *testing.T) {
	c1 := BuildLogReadCommand("docker:snowluma", 100, "")
	if !strings.HasPrefix(c1, "docker logs --tail 100 'snowluma'") {
		t.Fatalf("unexpected docker cmd: %s", c1)
	}
	c2 := BuildLogReadCommand("systemd:astrbot", 80, "error")
	if !strings.Contains(c2, "journalctl -u 'astrbot' -n 80") || !strings.Contains(c2, "grep -i -E 'error'") {
		t.Fatalf("unexpected systemd cmd: %s", c2)
	}
	c3 := BuildLogReadCommand("/var/log/nginx/error.log", 200, "")
	if !strings.HasPrefix(c3, "tail -n 200 '/var/log/nginx/error.log'") {
		t.Fatalf("unexpected file cmd: %s", c3)
	}
}
