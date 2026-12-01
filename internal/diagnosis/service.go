package diagnosis

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/hajimi11451/Linshu-Ops/internal/llm"
	"github.com/hajimi11451/Linshu-Ops/internal/monitor"
	"github.com/hajimi11451/Linshu-Ops/internal/sshclient"
	"github.com/hajimi11451/Linshu-Ops/internal/store"
)

// Service handles log discovery, live project log tailing (file / docker / systemd),
// and DeepSeek-powered automated & on-demand diagnosis with SHA-256 hash dedup.
type Service struct {
	store       *store.Store
	llm         *llm.Client
	monitor     *monitor.Service
	interval    time.Duration
	concurrency int
}

func NewService(st *store.Store, llmClient *llm.Client, mon *monitor.Service, interval time.Duration, concurrency int) *Service {
	if concurrency < 1 {
		concurrency = 4
	}
	return &Service{
		store:       st,
		llm:         llmClient,
		monitor:     mon,
		interval:    interval,
		concurrency: concurrency,
	}
}

// Start runs the periodic auto-diagnosis loop and weekly log cleanup until ctx is canceled.
func (s *Service) Start(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(s.interval)
		pruneTicker := time.NewTicker(24 * time.Hour)
		defer ticker.Stop()
		defer pruneTicker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.RunAutoDiagnosis(ctx)
			case <-pruneTicker.C:
				if pruned, err := s.store.PruneOldInfos(time.Now().AddDate(0, 0, -14)); err == nil && pruned > 0 {
					slog.Info("pruned expired alert records", "count", pruned)
				}
			}
		}
	}()
}

// BuildLogReadCommand supports three log source notations:
//   - "docker:<container>"  -> docker logs --tail N <container>
//   - "systemd:<unit>"      -> journalctl -u <unit> -n N --no-pager
//   - "/path/to/app.log"    -> tail -n N /path/to/app.log
func BuildLogReadCommand(logPath string, lines int, keyword string) string {
	if lines <= 0 {
		lines = 150
	}
	if lines > 500 {
		lines = 500
	}
	logPath = strings.TrimSpace(logPath)
	var base string
	switch {
	case strings.HasPrefix(strings.ToLower(logPath), "docker:"):
		name := strings.TrimSpace(logPath[len("docker:"):])
		base = fmt.Sprintf("docker logs --tail %d %s 2>&1", lines, sshclient.ShellQuote(name))
	case strings.HasPrefix(strings.ToLower(logPath), "systemd:"):
		unit := strings.TrimSpace(logPath[len("systemd:"):])
		base = fmt.Sprintf("journalctl -u %s -n %d --no-pager 2>&1", sshclient.ShellQuote(unit), lines)
	default:
		base = fmt.Sprintf("tail -n %d %s 2>&1", lines, sshclient.ShellQuote(logPath))
	}
	if kw := strings.TrimSpace(keyword); kw != "" {
		base = fmt.Sprintf("(%s) | grep -i -E %s | tail -n %d", base, sshclient.ShellQuote(kw), lines)
	}
	return base
}

// FetchLog reads project/service logs from a remote server via SSH.
func (s *Service) FetchLog(ctx context.Context, target sshclient.Target, logPath string, useSudo bool, lines int, keyword string) (string, error) {
	if strings.TrimSpace(logPath) == "" {
		return "", fmt.Errorf("日志路径不能为空（支持文件路径、docker:容器名 或 systemd:服务名）")
	}
	cmd := BuildLogReadCommand(logPath, lines, keyword)
	var res sshclient.Result
	var err error
	if useSudo {
		res, err = sshclient.ExecSudo(ctx, target, cmd)
	} else {
		res, err = sshclient.Exec(ctx, target, cmd)
	}
	if err != nil {
		return "", err
	}
	// Note: grep exits 1 when no lines match; treat empty output cleanly
	if res.ExitCode != 0 && keyword == "" && strings.TrimSpace(res.Output) != "" {
		low := strings.ToLower(res.Output)
		if strings.Contains(low, "no such file") || strings.Contains(low, "permission denied") || strings.Contains(low, "no such container") {
			return "", fmt.Errorf("读取日志失败: %s", res.Output)
		}
	}
	return strings.TrimSpace(res.Output), nil
}

// DiscoverLogPath probes Docker containers, systemd units, and standard log paths in one SSH call.
func (s *Service) DiscoverLogPath(ctx context.Context, target sshclient.Target, component string, useSudo bool) (string, error) {
	comp := strings.ToLower(strings.TrimSpace(component))
	if comp == "" {
		return "", fmt.Errorf("组件/项目名称不能为空")
	}

	candidates := knownLogPaths(comp)
	quotedCandidates := make([]string, 0, len(candidates))
	for _, p := range candidates {
		quotedCandidates = append(quotedCandidates, sshclient.ShellQuote(p))
	}

	script := fmt.Sprintf(`sh -c '
comp=%s
# 1. Check matching Docker container first
if command -v docker >/dev/null 2>&1; then
  cid=$(docker ps -a --format "{{.Names}}" 2>/dev/null | grep -i "$comp" | head -n 1)
  if [ -n "$cid" ]; then echo "docker:$cid"; exit 0; fi
fi
# 2. Check known log file paths
for f in %s; do
  if [ -f "$f" ]; then echo "$f"; exit 0; fi
done
# 3. Search /var/log for matching log files
found=$(find /var/log -maxdepth 3 -type f -iname "*${comp}*err*.log" -o -iname "*${comp}*.log" 2>/dev/null | head -n 1)
if [ -n "$found" ]; then echo "$found"; exit 0; fi
# 4. Check matching systemd service
if command -v systemctl >/dev/null 2>&1; then
  unit=$(systemctl list-units --type=service --all --no-legend 2>/dev/null | awk "{print \$1}" | grep -i "$comp" | head -n 1)
  if [ -n "$unit" ]; then echo "systemd:$unit"; exit 0; fi
fi
echo ""
'`, sshclient.ShellQuote(comp), strings.Join(quotedCandidates, " "))

	var res sshclient.Result
	var err error
	if useSudo {
		res, err = sshclient.ExecSudo(ctx, target, script)
	} else {
		res, err = sshclient.Exec(ctx, target, script)
	}
	if err != nil {
		return "", err
	}
	path := strings.TrimSpace(res.Output)
	if path == "" {
		return "", fmt.Errorf("未自动探测到 %s 的日志，可手动输入文件路径、docker:容器名 或 systemd:服务名", component)
	}
	return path, nil
}

// DetectComponents connects via SSH and discovers running services / Docker containers.
func (s *Service) DetectComponents(ctx context.Context, target sshclient.Target) ([]string, error) {
	script := `sh -c '
ps -eo comm 2>/dev/null | tr "A-Z" "a-z" | sort -u
echo "===DOCKER==="
docker ps --format "{{.Names}}" 2>/dev/null || true
'`
	res, err := sshclient.Exec(ctx, target, script)
	if err != nil {
		return nil, err
	}
	parts := strings.Split(res.Output, "===DOCKER===")
	psOut := parts[0]
	var found []string
	seen := map[string]bool{}
	add := func(name string) {
		if name != "" && !seen[name] {
			seen[name] = true
			found = append(found, name)
		}
	}
	for _, kw := range []struct{ needle, label string }{
		{"nginx", "Nginx"},
		{"mysqld", "MySQL"},
		{"mariadbd", "MariaDB"},
		{"postgres", "PostgreSQL"},
		{"redis", "Redis"},
		{"java", "Java"},
		{"python", "Python"},
		{"node", "Node.js"},
		{"caddy", "Caddy"},
		{"sshd", "SSH"},
	} {
		if strings.Contains(psOut, kw.needle) {
			add(kw.label)
		}
	}
	if len(parts) > 1 {
		for _, line := range strings.Split(strings.TrimSpace(parts[1]), "\n") {
			name := strings.TrimSpace(line)
			if name != "" {
				add("docker:" + name)
			}
		}
	}
	if len(found) == 0 {
		found = []string{"SSH", "Nginx", "Docker"}
	}
	return found, nil
}

// ExecuteDiagnosis fetches project logs and invokes the configured log-diagnosis AI for structured root-cause analysis.
func (s *Service) ExecuteDiagnosis(ctx context.Context, target sshclient.Target, component, logPath string, useSudo bool, lines int) (map[string]any, error) {
	return s.ExecuteDiagnosisWithProvider(ctx, nil, target, component, logPath, useSudo, lines)
}

// ExecuteDiagnosisWithProvider fetches project logs and runs structured diagnosis using either
// an explicit override EndpointConfig (when selected in Log Viewer) or the default diagnosis AI.
func (s *Service) ExecuteDiagnosisWithProvider(ctx context.Context, override *llm.EndpointConfig, target sshclient.Target, component, logPath string, useSudo bool, lines int) (map[string]any, error) {
	rawLog, err := s.FetchLog(ctx, target, logPath, useSudo, lines, "")
	if err != nil {
		return map[string]any{
			"rawLog":       err.Error(),
			"analysis":     "",
			"summary":      fmt.Sprintf("无法读取 %s 日志 (%s)", component, logPath),
			"riskLevel":    "高",
			"noLogData":    false,
			"fetchFailure": true,
		}, nil
	}
	if strings.TrimSpace(rawLog) == "" {
		return map[string]any{
			"rawLog":       "无",
			"analysis":     "",
			"summary":      "无",
			"riskLevel":    "无",
			"noLogData":    true,
			"fetchFailure": false,
		}, nil
	}

	ep := s.llm.DiagnosisEndpoint()
	if override != nil {
		ep = *override
	}
	analysis, rawJSON, err := s.llm.AnalyzeLogWith(ctx, ep, component, rawLog)
	if err != nil {
		return nil, err
	}
	risk := monitor.NormalizeRiskLevel(analysis.RiskLevel)
	analysis.RiskLevel = risk
	if rawJSON == "" {
		b, _ := json.Marshal(analysis)
		rawJSON = string(b)
	}
	return map[string]any{
		"rawLog":           rawLog,
		"analysis":         rawJSON,
		"analysisStruct":   analysis,
		"summary":          analysis.ErrorSummary,
		"analysisResult":   analysis.AnalysisResult,
		"suggestedActions": analysis.SuggestedActions,
		"riskLevel":        risk,
		"modelUsed":        ep.Model,
		"apiTypeUsed":      ep.APIType,
		"noLogData":        false,
		"fetchFailure":     false,
	}, nil
}

// RunAutoDiagnosis concurrently scans enabled log configs, skipping DeepSeek calls when log hash hasn't changed.
func (s *Service) RunAutoDiagnosis(ctx context.Context) {
	if !s.llm.DiagnosisConfigured() {
		return
	}
	configs, err := s.store.ListEnabledConfigsByKey(store.ConfigKeyErrorLogPath)
	if err != nil || len(configs) == 0 {
		return
	}

	sem := make(chan struct{}, s.concurrency)
	var wg sync.WaitGroup
	for _, cfg := range configs {
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(c *store.ComponentConfig) {
			defer wg.Done()
			defer func() { <-sem }()
			s.diagnoseConfig(ctx, c)
		}(cfg)
	}
	wg.Wait()
}

func (s *Service) diagnoseConfig(ctx context.Context, cfg *store.ComponentConfig) {
	target := sshclient.Target{
		Host:       cfg.ServerIP,
		Username:   cfg.Username,
		Password:   cfg.Password,
		PrivateKey: cfg.PrivateKey,
	}
	// If this log config omitted credentials, inherit from system_monitor config on same server
	if target.Password == "" && target.PrivateKey == "" {
		if cred, err := s.store.FindServerCredentials(cfg.UserID, cfg.ServerIP); err == nil {
			if target.Username == "" {
				target.Username = cred.Username
			}
			target.Password = cred.Password
			target.PrivateKey = cred.PrivateKey
		}
	}

	rawLog, err := s.FetchLog(ctx, target, cfg.ConfigValue, cfg.UseSudo, 120, "")
	if err != nil {
		slog.Warn("auto diagnosis log fetch failed", "server", cfg.ServerIP, "component", cfg.Component, "err", err)
		return
	}
	if strings.TrimSpace(rawLog) == "" {
		return
	}

	// 行业标准零 Token 预筛（OTel/RFC 5424 级别过滤 + Drain 模板归一化折叠）
	triage := TriageLogs(rawLog)
	if !triage.HasAnomaly {
		return
	}
	if triage.Fingerprint == cfg.LastLogHash {
		return
	}

	analysis, _, err := s.llm.AnalyzeLog(ctx, cfg.Component, triage.Digest)
	if err != nil {
		slog.Warn("auto diagnosis llm failed", "server", cfg.ServerIP, "component", cfg.Component, "err", err)
		return
	}
	_ = s.store.UpdateConfigLogHash(cfg.ID, triage.Fingerprint)

	risk := monitor.NormalizeRiskLevel(analysis.RiskLevel)
	if risk == "无" {
		return
	}
	actionsJSON, _ := json.Marshal(analysis.SuggestedActions)
	_ = s.store.InsertInfo(&store.Information{
		UserID:           cfg.UserID,
		ServerIP:         sshclient.NormalizeServerIP(cfg.ServerIP),
		Component:        analysis.Component,
		ErrorSummary:     analysis.ErrorSummary,
		AnalysisResult:   analysis.AnalysisResult,
		SuggestedActions: string(actionsJSON),
		RawLog:           triage.Digest,
		RiskLevel:        risk,
		CreatedAt:        time.Now(),
	})
}

func knownLogPaths(comp string) []string {
	switch {
	case strings.Contains(comp, "nginx"):
		return []string{"/var/log/nginx/error.log", "/usr/local/nginx/logs/error.log"}
	case strings.Contains(comp, "mysql"), strings.Contains(comp, "mariadb"):
		return []string{"/var/log/mysql/error.log", "/var/log/mysqld.log", "/var/log/mariadb/mariadb.log"}
	case strings.Contains(comp, "redis"):
		return []string{"/var/log/redis/redis-server.log", "/var/log/redis/redis.log"}
	case strings.Contains(comp, "tomcat"):
		return []string{"/var/log/tomcat9/catalina.out", "/opt/tomcat/logs/catalina.out", "/usr/local/tomcat/logs/catalina.out"}
	case strings.Contains(comp, "ssh"):
		return []string{"/var/log/auth.log", "/var/log/secure"}
	case strings.Contains(comp, "sys"), strings.Contains(comp, "kernel"):
		return []string{"/var/log/syslog", "/var/log/messages"}
	default:
		return []string{
			fmt.Sprintf("/var/log/%s/error.log", comp),
			fmt.Sprintf("/var/log/%s.log", comp),
		}
	}
}
