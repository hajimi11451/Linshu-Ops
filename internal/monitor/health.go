package monitor

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/hajimi11451/Linshu-Ops/internal/store"
)

const AlertWindowMinutes = 10

// NormalizeRiskLevel standardizes risk levels to 高 / 中 / 低 / 无.
func NormalizeRiskLevel(raw string) string {
	v := strings.TrimSpace(raw)
	switch v {
	case "高", "中", "低", "无":
		return v
	}
	low := strings.ToLower(v)
	switch {
	case strings.Contains(low, "high"), strings.Contains(low, "critical"), strings.Contains(low, "fatal"), strings.Contains(low, "danger"), strings.Contains(low, "error"):
		return "高"
	case strings.Contains(low, "medium"), strings.Contains(low, "warn"), strings.Contains(low, "moderate"):
		return "中"
	case strings.Contains(low, "low"), strings.Contains(low, "info"), strings.Contains(low, "notice"):
		return "低"
	case strings.Contains(low, "none"), strings.Contains(low, "normal"), strings.Contains(low, "safe"), strings.Contains(low, "ok"), strings.Contains(low, "healthy"), low == "":
		return "无"
	default:
		return "中"
	}
}

// BuildHealthState computes the 0-100 health score matching the Vue 3 Dashboard contract.
func BuildHealthState(st *store.Store, userID int64, serverIP string, current map[string]any, history []MetricPoint) map[string]any {
	since := time.Now().Add(-AlertWindowMinutes * time.Minute)
	recentInfos, _ := st.ListRecentInfos(userID, serverIP, since)

	riskSummary := map[string]int{"高": 0, "中": 0, "低": 0, "无": 0}
	for _, info := range recentInfos {
		riskSummary[NormalizeRiskLevel(info.RiskLevel)]++
	}
	highCnt := riskSummary["高"]
	medCnt := riskSummary["中"]
	lowCnt := riskSummary["低"]
	normCnt := riskSummary["无"]
	activeCnt := highCnt + medCnt + lowCnt

	cpuUsage, hasCPU := extractFloatPtr(current["cpuUsage"])
	memUsage, hasMem := extractFloatPtr(current["memUsage"])

	if !hasCPU && !hasMem && len(history) == 0 && activeCnt == 0 {
		return map[string]any{
			"score":               0,
			"level":               "warning",
			"label":               "待采样",
			"description":         "暂未获取到 CPU 与内存监控数据，请稍候等待首次采样。",
			"reasons":             []string{"当前服务器还没有最新监控数据，系统将继续采集 CPU 与内存状态。"},
			"cpuUsage":            0.0,
			"memUsage":            0.0,
			"riskSummary":         riskSummary,
			"activeAlertCount":    0,
			"highRiskCount":       0,
			"mediumRiskCount":     0,
			"lowRiskCount":        0,
			"normalCount":         normCnt,
			"totalLogsCount":      len(recentInfos),
			"recentWindowMinutes": AlertWindowMinutes,
		}
	}

	score := 100.0
	score -= float64(highCnt) * 18
	score -= float64(medCnt) * 8
	score -= float64(lowCnt) * 4

	if hasCPU && cpuUsage > 30 {
		score -= (cpuUsage - 30) * 0.6
	}
	if hasMem && memUsage > 35 {
		score -= (memUsage - 35) * 0.5
	}

	veryHighCPU := hasCPU && cpuUsage >= 85
	veryHighMem := hasMem && memUsage >= 85
	highCPU := hasCPU && cpuUsage >= 70
	highMem := hasMem && memUsage >= 80
	if veryHighCPU {
		score -= 8
	}
	if veryHighMem {
		score -= 8
	}

	finalScore := int(math.Round(clamp(score, 0, 100)))
	level := "success"
	label := "稳定"
	desc := "暂无告警，CPU 与内存占用保持在健康区间。"

	if highCnt > 0 || (veryHighCPU && veryHighMem) {
		level = "error"
		label = "高风险"
		if highCnt > 0 {
			desc = "检测到高风险告警，建议立即排查关键服务与异常事件。"
		} else {
			desc = "CPU 与内存占用都处于高位，系统正承受较大压力。"
		}
		if finalScore > 49 {
			finalScore = 49
		}
		if finalScore < 12 {
			finalScore = 12
		}
	} else if highCPU || highMem || medCnt > 0 || lowCnt > 0 {
		level = "warning"
		label = "需关注"
		if medCnt > 0 || lowCnt > 0 {
			desc = "存在非高危告警或资源波动，建议持续观察系统状态。"
		} else {
			desc = "资源占用偏高，建议关注热点进程、容量和服务响应。"
		}
		if finalScore > 79 {
			finalScore = 79
		}
		if finalScore < 50 {
			finalScore = 50
		}
	} else if finalScore < 80 {
		finalScore = 80
	}

	var reasons []string
	if highCnt > 0 {
		reasons = append(reasons, fmt.Sprintf("近 %d 分钟内存在 %d 条高风险告警", AlertWindowMinutes, highCnt))
	}
	if medCnt+lowCnt > 0 {
		reasons = append(reasons, fmt.Sprintf("近 %d 分钟内存在 %d 条需关注告警", AlertWindowMinutes, medCnt+lowCnt))
	}
	if hasCPU {
		reasons = append(reasons, fmt.Sprintf("CPU 当前占用 %.1f%%", cpuUsage))
	}
	if hasMem {
		reasons = append(reasons, fmt.Sprintf("内存当前占用 %.1f%%", memUsage))
	}
	if len(reasons) == 0 {
		reasons = append(reasons, "当前未发现异常信号，系统整体运行平稳")
	}

	return map[string]any{
		"score":               finalScore,
		"level":               level,
		"label":               label,
		"description":         desc,
		"reasons":             reasons,
		"cpuUsage":            round1(cpuUsage),
		"memUsage":            round1(memUsage),
		"riskSummary":         riskSummary,
		"activeAlertCount":    activeCnt,
		"highRiskCount":       highCnt,
		"mediumRiskCount":     medCnt,
		"lowRiskCount":        lowCnt,
		"normalCount":         normCnt,
		"totalLogsCount":      len(recentInfos),
		"recentWindowMinutes": AlertWindowMinutes,
	}
}

func extractFloatPtr(v any) (float64, bool) {
	switch x := v.(type) {
	case *float64:
		if x == nil {
			return 0, false
		}
		return *x, true
	case float64:
		return x, true
	case int:
		return float64(x), true
	default:
		return 0, false
	}
}
