package agent

import (
	"regexp"
	"strings"
)

type RiskAssessment struct {
	IsHighRisk bool
	RiskLevel  string // "高" | "中" | "低"
	Reason     string
}

var highRiskRules = []struct {
	re     *regexp.Regexp
	reason string
}{
	{regexp.MustCompile(`(?i)\brm\s+-[a-z]*r[a-z]*f[a-z]*\s+(/($|\s|\*)|~|/root|/home|/etc|/usr|/var|/boot)`), "递归强制删除关键系统目录"},
	{regexp.MustCompile(`(?i)\brm\s+-[a-z]*f[a-z]*r[a-z]*\s+(/($|\s|\*)|~|/root|/home|/etc|/usr|/var|/boot)`), "递归强制删除关键系统目录"},
	{regexp.MustCompile(`(?i)\bmkfs(\.[a-z0-9]+)?\b`), "格式化磁盘分区"},
	{regexp.MustCompile(`(?i)\bdd\s+.*\bof=/dev/`), "直接覆写块设备数据"},
	{regexp.MustCompile(`(?i)\b(shutdown|poweroff|halt|reboot|init\s+[06])\b`), "关闭或重启服务器"},
	{regexp.MustCompile(`(?i)\bchmod\s+(-R\s+)?777\s+/(\s|$)`), "递归修改根目录危险权限"},
	{regexp.MustCompile(`(?i)\b(userdel|passwd)\s+.*root\b`), "修改或删除 root 系统账号"},
	{regexp.MustCompile(`(?i)>\s*/etc/(passwd|shadow|sudoers|fstab|hosts)`), "直接覆写关键系统配置文件"},
	{regexp.MustCompile(`:\(\)\s*\{\s*:\s*\|\s*:\s*&\s*\}\s*;\s*:`), "Fork 炸弹拒绝服务命令"},
	{regexp.MustCompile(`(?i)\biptables\s+(-F|--flush)\b`), "清空防火墙规则可能导致断连"},
	{regexp.MustCompile(`(?i)\bsystemctl\s+(stop|disable|mask)\s+(ssh|sshd)\b`), "停止 SSH 服务会导致失去远程连接"},
}

var mediumRiskPatterns = []string{
	"systemctl restart", "systemctl stop", "docker rm", "docker stop", "docker restart",
	"kill -9", "pkill", "killall", "rm -rf", "rm -f", "mv ", "sed -i", "apt remove", "apt purge", "yum remove",
}

// AssessCommand inspects a shell command and returns its risk level and reason.
func AssessCommand(cmd string) RiskAssessment {
	trimmed := strings.TrimSpace(cmd)
	if trimmed == "" {
		return RiskAssessment{RiskLevel: "低"}
	}
	for _, rule := range highRiskRules {
		if rule.re.MatchString(trimmed) {
			return RiskAssessment{
				IsHighRisk: true,
				RiskLevel:  "高",
				Reason:     rule.reason,
			}
		}
	}
	low := strings.ToLower(trimmed)
	for _, pat := range mediumRiskPatterns {
		if strings.Contains(low, pat) {
			return RiskAssessment{
				IsHighRisk: false,
				RiskLevel:  "中",
				Reason:     "可能影响正在运行的服务或文件状态",
			}
		}
	}
	return RiskAssessment{RiskLevel: "低"}
}
