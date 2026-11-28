package monitor

import "testing"

func TestParseSampleOutput(t *testing.T) {
	raw := `
CPU=23.4
MEM=67.8 3879731 1249280
NET=123456789 987654321
DSK=4096000 8192000
UP=1269000
LOAD=1.53 1.39 1.04
DF=77% 22G/29G
CORES=4
ARCH=aarch64
OS=Ubuntu 22.04.5 LTS
TEMP=47200
`
	got := parseSampleOutput(raw)
	if got.cpuPct != 23.4 || got.memPct != 67.8 {
		t.Fatalf("unexpected cpu/mem: %+v", got)
	}
	if got.netRx != 123456789 || got.diskWrite != 8192000 {
		t.Fatalf("unexpected net/disk: %+v", got)
	}
	if got.cpuTemp != "47.2°C" {
		t.Fatalf("expected 47.2°C, got %q", got.cpuTemp)
	}
	if got.osName != "Ubuntu 22.04.5 LTS" {
		t.Fatalf("unexpected os: %q", got.osName)
	}
}

func TestNormalizeRiskLevel(t *testing.T) {
	if NormalizeRiskLevel("critical") != "高" {
		t.Fatalf("critical should normalize to 高")
	}
	if NormalizeRiskLevel("warning") != "中" {
		t.Fatalf("warning should normalize to 中")
	}
	if NormalizeRiskLevel("normal") != "无" {
		t.Fatalf("normal should normalize to 无")
	}
}
