package diagnosis

import (
	"strings"
	"testing"
)

func TestTriageLogsSkipsHealthyInfoAndDebug(t *testing.T) {
	raw := strings.Join([]string{
		`time=2026-11-28T19:00:01+08:00 level=INFO msg="heartbeat ok" error_count=0`,
		`{"time":"2026-11-28T19:00:05Z","level":"debug","msg":"retrying cache check"}`,
		`{"time":"2026-11-28T19:00:10Z","level":"info","msg":"request finished, 0 errors"}`,
		`Nov 28 19:00:12 ubuntu22 systemd[1]: Started Daily apt download activities.`,
	}, "\n")

	res := TriageLogs(raw)
	if res.HasAnomaly {
		t.Fatalf("expected healthy INFO/DEBUG logs to be skipped, got %+v", res)
	}
}

func TestTriageLogsCollapsesRotatingSSHBruteForce(t *testing.T) {
	scan1 := strings.Join([]string{
		`Nov 28 19:01:01 vps sshd[1101]: Failed password for invalid user admin from 1.2.3.4 port 50123 ssh2`,
		`Nov 28 19:01:02 vps sshd[1102]: Failed password for invalid user test from 5.6.7.8 port 50124 ssh2`,
		`Nov 28 19:01:03 vps sshd[1103]: Failed password for invalid user ubuntu from 9.10.11.12 port 50125 ssh2`,
	}, "\n")

	scan2 := strings.Join([]string{
		`Nov 28 19:11:01 vps sshd[2201]: Failed password for invalid user postgres from 45.67.89.10 port 60222 ssh2`,
		`Nov 28 19:11:02 vps sshd[2202]: Failed password for invalid user oracle from 99.88.77.66 port 60223 ssh2`,
	}, "\n")

	r1 := TriageLogs(scan1)
	r2 := TriageLogs(scan2)
	if !r1.HasAnomaly || !r2.HasAnomaly {
		t.Fatalf("expected SSH brute-force lines to be detected")
	}
	if r1.Unique != 1 || r1.Matched != 3 {
		t.Fatalf("expected 3 rotating SSH lines collapsed into 1 template, got matched=%d unique=%d", r1.Matched, r1.Unique)
	}
	if !strings.Contains(r1.Digest, "[x3]") {
		t.Fatalf("expected [x3] count in digest, got:\n%s", r1.Digest)
	}
	if r1.Fingerprint != r2.Fingerprint {
		t.Fatalf("expected same fingerprint for rotating IPs/usernames:\n  fp1=%s\n  fp2=%s", r1.Fingerprint, r2.Fingerprint)
	}

	// New distinct security event (successful login) MUST change fingerprint immediately
	scan3 := scan2 + "\n" + `Nov 28 19:12:00 vps sshd[2209]: Accepted password for xiangyu from 39.182.181.190 port 55555 ssh2`
	r3 := TriageLogs(scan3)
	if r3.Fingerprint == r2.Fingerprint {
		t.Fatalf("expected new Accepted password event to produce a new fingerprint")
	}
	if r3.Unique != 2 {
		t.Fatalf("expected 2 unique templates, got %d", r3.Unique)
	}

	// Same user + same IP on a different ephemeral port keeps the same fingerprint (no polling spam)
	scan3Repeat := scan2 + "\n" + `Nov 28 19:12:30 vps sshd[2215]: Accepted password for xiangyu from 39.182.181.190 port 55678 ssh2`
	r3Repeat := TriageLogs(scan3Repeat)
	if r3Repeat.Fingerprint != r3.Fingerprint {
		t.Fatalf("expected same accepted user+IP with new port to keep same fingerprint")
	}

	// Different stranger IP succeeding MUST produce a brand-new fingerprint!
	scan4Stranger := scan3Repeat + "\n" + `Nov 28 19:13:00 vps sshd[2220]: Accepted password for root from 8.8.8.8 port 44444 ssh2`
	r4 := TriageLogs(scan4Stranger)
	if r4.Fingerprint == r3.Fingerprint {
		t.Fatalf("expected stranger IP Accepted password to trigger a new fingerprint")
	}
}

func TestTriageLogsDetectsStructuredAndAppErrors(t *testing.T) {
	raw := strings.Join([]string{
		`time=2026-11-28T19:00:01+08:00 level=INFO msg="GET /health 200"`,
		`{"level":"error","msg":"dial tcp 127.0.0.1:3306: connection refused","req":"550e8400-e29b-41d4-a716-446655440000"}`,
		`{"level":"error","msg":"dial tcp 127.0.0.1:3306: connection refused","req":"660e8400-e29b-41d4-a716-446655441111"}`,
		`2026/11/28 19:00:08 [error] 42#42: *99 upstream timed out (110: Connection timed out)`,
	}, "\n")

	res := TriageLogs(raw)
	if !res.HasAnomaly {
		t.Fatalf("expected error lines to trigger triage")
	}
	if res.Matched != 3 || res.Unique != 2 {
		t.Fatalf("expected matched=3 unique=2 (INFO skipped, 2 identical JSON errors collapsed), got matched=%d unique=%d\n%s",
			res.Matched, res.Unique, res.Digest)
	}
}
