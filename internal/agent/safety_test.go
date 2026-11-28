package agent

import "testing"

func TestAssessCommand(t *testing.T) {
	if r := AssessCommand("rm -rf /"); !r.IsHighRisk || r.RiskLevel != "高" {
		t.Fatalf("expected high risk for rm -rf /, got %+v", r)
	}
	if r := AssessCommand("systemctl stop sshd"); !r.IsHighRisk {
		t.Fatalf("expected high risk for stopping sshd")
	}
	if r := AssessCommand("docker restart nginx"); r.IsHighRisk || r.RiskLevel != "中" {
		t.Fatalf("expected medium risk for docker restart, got %+v", r)
	}
	if r := AssessCommand("df -h && free -h"); r.IsHighRisk || r.RiskLevel != "低" {
		t.Fatalf("expected low risk for read-only command, got %+v", r)
	}
}
