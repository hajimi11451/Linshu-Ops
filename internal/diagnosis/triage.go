package diagnosis

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// TriageResult 保存本地零 Token 预筛与模板折叠的结果。
// 遵循两项行业通用实践：
//   1. 严重度分级（RFC 5424 / OpenTelemetry）：只关注 WARN/ERROR/FATAL 及明确异常，跳过常规 DEBUG/INFO。
//   2. Drain 风格模板归一化：将时间、IP、端口、UUID、数字替换为 <*> 并折叠重复行，按模板集合算指纹去重。
type TriageResult struct {
	HasAnomaly  bool   // 是否命中异常日志（false 时直接跳过 AI 调用，0 Token）
	Fingerprint string // 归一化模板集合的 SHA-256 指纹（与 LastLogHash 对比去重）
	Digest      string // 压缩后的精华日志摘要（含重复计数 + 真实样例），用于发给 DeepSeek
	Matched     int    // 命中的原始异常行数
	Unique      int    // 折叠后的独立异常模板数
}

var (
	// 结构化日志（JSON / logfmt）中显式声明的日志级别
	reStructuredLevel = regexp.MustCompile(`(?i)(?:"(?:level|severity|severity_text|log\.level)"\s*:\s*"([a-z]+)"|\b(?:level|lvl|severity)=["']?([a-z]+)["']?)`)

	// 常见无害文本误报过滤（如 "0 errors"、"err=<nil>"、"error=nil"）
	reBenignZeroErr = regexp.MustCompile(`(?i)\b(0\s+errors?|errors?\s*[:=]\s*(0|none|nil|null|<nil>|false)|err\s*=\s*(nil|<nil>))\b`)

	// 非结构化文本日志中的标准严重度词与故障/安全关键词
	reAnomalyText = regexp.MustCompile(`(?i)(\[(?:warn|warning|err|error|crit|critical|alert|emerg|fatal)\]|(?:^|[\s:|])(?:warn|warning|error|crit|critical|fatal|panic)(?:[\s:|\]]|$)|\b(?:exception|traceback|segfault|out of memory|oom-killer|killed process|no space left|disk full|connection refused|timed out|timeout|permission denied|too many open files|broken pipe|deadlock|failed password|invalid user|authentication failure|accepted password|accepted publickey|possible break-in)\b|\b(?:502|503|504)\s+(?:bad gateway|service unavailable|gateway timeout))`)

	// Drain 风格动态参数归一化规则（去掉时间戳、IP、UUID、数字等易变部分）
	reLeadingISO    = regexp.MustCompile(`^\s*\d{4}[-/]\d{2}[-/]\d{2}[T\s]\d{2}:\d{2}:\d{2}(?:[.,]\d+)?(?:Z|[+-]\d{2}:?\d{2})?\s*`)
	reLeadingSyslog = regexp.MustCompile(`^\s*[A-Z][a-z]{2}\s+\d{1,2}\s+\d{2}:\d{2}:\d{2}\s*`)
	reUUID          = regexp.MustCompile(`(?i)\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`)
	reIPv4Port      = regexp.MustCompile(`\b\d{1,3}(?:\.\d{1,3}){3}(?::\d+)?\b`)
	reSSHUser       = regexp.MustCompile(`(?i)\b(invalid user|for invalid user|for user|for)\s+\S+(\s+from\b)`)
	reHex           = regexp.MustCompile(`\b0x[0-9a-fA-F]+\b`)
	rePortNum       = regexp.MustCompile(`(?i)\bport\s+\d+\b`)
	reBracketPID    = regexp.MustCompile(`\[\d+\]`)
	reLongDigits    = regexp.MustCompile(`\b\d{2,}\b`)
	reMultiSpace    = regexp.MustCompile(`\s+`)
	reAcceptedLogin = regexp.MustCompile(`(?i)\baccepted\s+(?:password|publickey)\b`)
)

// isNotableLine 按 RFC 5424 / OTel 严重度判断单行日志是否值得关注。
func isNotableLine(line string) bool {
	s := strings.TrimSpace(line)
	if s == "" {
		return false
	}

	// 1. 优先信任结构化日志显式标注的 level 字段（避免 INFO 里出现 error 字样导致误报）
	if m := reStructuredLevel.FindStringSubmatch(s); m != nil {
		lvl := strings.ToLower(m[1])
		if lvl == "" {
			lvl = strings.ToLower(m[2])
		}
		switch lvl {
		case "trace", "debug", "info", "notice":
			return false
		case "warn", "warning", "err", "error", "crit", "critical", "fatal", "panic", "alert", "emerg":
			return true
		}
	}

	// 2. 排除明确的“0 错误 / err=nil”统计行
	if reBenignZeroErr.MatchString(s) {
		return false
	}

	// 3. 常规半结构化/纯文本日志匹配标准级别与典型故障/安全事件
	return reAnomalyText.MatchString(s)
}

// normalizeTemplate 将易变字段（时间、IP、端口、UUID、账号名、数字）替换为 <*>，
// 使同类型重复报错或肉鸡换 IP 扫端口折叠成同一条模板。
// 例外：对 SSH 登录成功（Accepted password/publickey）保留用户名与来源 IP，
// 防止正常本机巡检 IP 与陌生异地 IP 登录被误合并为同一指纹。
func normalizeTemplate(line string) string {
	s := strings.TrimSpace(line)
	s = reLeadingISO.ReplaceAllString(s, "")
	s = reLeadingSyslog.ReplaceAllString(s, "")
	if reAcceptedLogin.MatchString(s) {
		s = rePortNum.ReplaceAllString(s, "port <*>")
		s = reBracketPID.ReplaceAllString(s, "[<*>]")
		s = reMultiSpace.ReplaceAllString(s, " ")
		return strings.TrimSpace(s)
	}
	s = reUUID.ReplaceAllString(s, "<*>")
	s = reIPv4Port.ReplaceAllString(s, "<*>")
	s = reSSHUser.ReplaceAllString(s, "$1 <*>$2")
	s = reHex.ReplaceAllString(s, "<*>")
	s = reLongDigits.ReplaceAllString(s, "<*>")
	s = reMultiSpace.ReplaceAllString(s, " ")
	return strings.TrimSpace(s)
}

type templateBucket struct {
	template string
	sample   string
	count    int
}

// TriageLogs 对拉取到的原始日志执行本地预筛、模板折叠和指纹生成。
func TriageLogs(rawLog string) TriageResult {
	const maxTemplatesInDigest = 25

	var buckets []*templateBucket
	indexByTpl := make(map[string]int)
	matched := 0

	for _, rawLine := range strings.Split(rawLog, "\n") {
		line := strings.TrimSpace(rawLine)
		if !isNotableLine(line) {
			continue
		}
		matched++
		tpl := normalizeTemplate(line)
		if tpl == "" {
			tpl = line
		}
		if idx, ok := indexByTpl[tpl]; ok {
			buckets[idx].count++
		} else {
			indexByTpl[tpl] = len(buckets)
			buckets = append(buckets, &templateBucket{
				template: tpl,
				sample:   line,
				count:    1,
			})
		}
	}

	if len(buckets) == 0 {
		return TriageResult{HasAnomaly: false}
	}

	// 按模板文本排序计算稳定的 SHA-256 指纹（不受时间滚动和换 IP 影响）
	tplKeys := make([]string, len(buckets))
	for i, b := range buckets {
		tplKeys[i] = b.template
	}
	sort.Strings(tplKeys)
	sum := sha256.Sum256([]byte(strings.Join(tplKeys, "\n")))

	// 组装精简摘要：重复多次的标注 [xN] 并附带 1 条真实样例
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("异常预筛摘要：共命中 %d 行，折叠为 %d 类独立模式：\n", matched, len(buckets)))
	limit := len(buckets)
	if limit > maxTemplatesInDigest {
		limit = maxTemplatesInDigest
	}
	for _, b := range buckets[:limit] {
		if b.count > 1 {
			sb.WriteString(fmt.Sprintf("[x%d] %s\n", b.count, b.sample))
		} else {
			sb.WriteString(b.sample + "\n")
		}
	}
	if len(buckets) > limit {
		sb.WriteString(fmt.Sprintf("...（其余 %d 类模式已省略）\n", len(buckets)-limit))
	}

	return TriageResult{
		HasAnomaly:  true,
		Fingerprint: hex.EncodeToString(sum[:]),
		Digest:      strings.TrimSpace(sb.String()),
		Matched:     matched,
		Unique:      len(buckets),
	}
}
