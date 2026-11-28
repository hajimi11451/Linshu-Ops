package monitor

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hajimi11451/Linshu-Ops/internal/sshclient"
	"github.com/hajimi11451/Linshu-Ops/internal/store"
)

// MetricPoint matches the Vue 3 frontend MetricDTO JSON structure.
type MetricPoint struct {
	Time                 string   `json:"time"`
	CPUUsage             *float64 `json:"cpuUsage"`
	MemUsage             *float64 `json:"memUsage"`
	NetRxBytesPerSec     *float64 `json:"netRxBytesPerSec"`
	NetTxBytesPerSec     *float64 `json:"netTxBytesPerSec"`
	DiskReadBytesPerSec  *float64 `json:"diskReadBytesPerSec"`
	DiskWriteBytesPerSec *float64 `json:"diskWriteBytesPerSec"`
}

// Settings controls which metric categories are collected for a server.
type Settings struct {
	CPUEnabled       bool `json:"cpuEnabled"`
	MemEnabled       bool `json:"memEnabled"`
	NetRxEnabled     bool `json:"netRxEnabled"`
	NetTxEnabled     bool `json:"netTxEnabled"`
	DiskReadEnabled  bool `json:"diskReadEnabled"`
	DiskWriteEnabled bool `json:"diskWriteEnabled"`
}

func DefaultSettings() Settings {
	return Settings{
		CPUEnabled:       true,
		MemEnabled:       true,
		NetRxEnabled:     true,
		NetTxEnabled:     true,
		DiskReadEnabled:  true,
		DiskWriteEnabled: true,
	}
}

func ParseSettings(raw string) Settings {
	s := DefaultSettings()
	raw = strings.TrimSpace(raw)
	if raw == "" || !strings.HasPrefix(raw, "{") {
		return s
	}
	var m map[string]bool
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return s
	}
	if v, ok := m["cpuEnabled"]; ok {
		s.CPUEnabled = v
	}
	if v, ok := m["memEnabled"]; ok {
		s.MemEnabled = v
	}
	if v, ok := m["netRxEnabled"]; ok {
		s.NetRxEnabled = v
	}
	if v, ok := m["netTxEnabled"]; ok {
		s.NetTxEnabled = v
	}
	if v, ok := m["diskReadEnabled"]; ok {
		s.DiskReadEnabled = v
	}
	if v, ok := m["diskWriteEnabled"]; ok {
		s.DiskWriteEnabled = v
	}
	return s
}

func (s Settings) AnyEnabled() bool {
	return s.CPUEnabled || s.MemEnabled || s.NetRxEnabled || s.NetTxEnabled || s.DiskReadEnabled || s.DiskWriteEnabled
}

func (s Settings) ToJSON() string {
	b, _ := json.Marshal(s)
	return string(b)
}

func (s Settings) ToMap() map[string]bool {
	return map[string]bool{
		"cpuEnabled":       s.CPUEnabled,
		"memEnabled":       s.MemEnabled,
		"netRxEnabled":     s.NetRxEnabled,
		"netTxEnabled":     s.NetTxEnabled,
		"diskReadEnabled":  s.DiskReadEnabled,
		"diskWriteEnabled": s.DiskWriteEnabled,
	}
}

type counterSnapshot struct {
	netRx     float64
	netTx     float64
	diskRead  float64
	diskWrite float64
	at        time.Time
}

// Service collects remote Linux server metrics concurrently using a single combined SSH command per host.
type Service struct {
	store         *store.Store
	interval      time.Duration
	concurrency   int
	maxHistory    int
	mu            sync.RWMutex
	history       map[string][]MetricPoint
	current       map[string]map[string]any
	counters      map[string]counterSnapshot
	collectMu     sync.Mutex
	collecting    bool
}

func NewService(st *store.Store, interval time.Duration, concurrency, maxHistory int) *Service {
	if concurrency < 1 {
		concurrency = 4
	}
	if maxHistory < 60 {
		maxHistory = 720
	}
	return &Service{
		store:       st,
		interval:    interval,
		concurrency: concurrency,
		maxHistory:  maxHistory,
		history:     make(map[string][]MetricPoint),
		current:     make(map[string]map[string]any),
		counters:    make(map[string]counterSnapshot),
	}
}

// Start launches the background polling loop until ctx is canceled.
func (s *Service) Start(ctx context.Context) {
	go func() {
		// Immediate startup probe
		s.CollectAll(ctx)

		ticker := time.NewTicker(s.interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.CollectAll(ctx)
			}
		}
	}()
}

// singleCommandScript collects all host telemetry in ONE SSH exec (~0.35s) to minimize CPU & network overhead.
const singleCommandScript = `sh -c '
read _ a1 b1 c1 d1 e1 f1 g1 _ < /proc/stat
sleep 0.3
read _ a2 b2 c2 d2 e2 f2 g2 _ < /proc/stat
tot=$(( (a2+b2+c2+d2+e2+f2+g2) - (a1+b1+c1+d1+e1+f1+g1) ))
idl=$(( (d2+e2) - (d1+e1) ))
cpu=$(awk -v t="$tot" -v i="$idl" "BEGIN{if(t>0) printf \"%.1f\", (t-i)*100/t; else print 0}")
mem=$(awk "/MemTotal/{t=\$2} /MemAvailable/{a=\$2} END{if(t>0) printf \"%.1f %.0f %.0f\", (t-a)*100/t, t, a; else print \"0 0 0\"}" /proc/meminfo)
net=$(awk "NR>2 {gsub(/:/,\"\",\$1); i=\$1; if(i!=\"lo\" && i!~/^(docker|veth|br-|virbr|vmnet|zt|tailscale|tun|tap)/){rx+=\$2; tx+=\$10}} END{printf \"%.0f %.0f\", rx+0, tx+0}" /proc/net/dev)
dsk=$(awk "\$3 ~ /^(sd[a-z]+|vd[a-z]+|xvd[a-z]+|nvme[0-9]+n[0-9]+|mmcblk[0-9]+)$/ {r+=\$6*512; w+=\$10*512} END{printf \"%.0f %.0f\", r+0, w+0}" /proc/diskstats)
up=$(awk "{print int(\$1)}" /proc/uptime)
ld=$(awk "{print \$1\" \"\$2\" \"\$3}" /proc/loadavg)
dfroot=$(df -h / 2>/dev/null | awk "NR==2{print \$5\" \"\$3\"/\"\$2}")
cores=$(nproc 2>/dev/null || grep -c ^processor /proc/cpuinfo 2>/dev/null || echo 1)
arch=$(uname -m 2>/dev/null || echo linux)
osn=$(awk -F= "/^PRETTY_NAME=/{gsub(/\"/,\"\",\$2); print \$2; exit}" /etc/os-release 2>/dev/null || uname -s)
temp=$(cat /sys/class/thermal/thermal_zone0/temp 2>/dev/null || echo "")
echo "CPU=$cpu"
echo "MEM=$mem"
echo "NET=$net"
echo "DSK=$dsk"
echo "UP=$up"
echo "LOAD=$ld"
echo "DF=$dfroot"
echo "CORES=$cores"
echo "ARCH=$arch"
echo "OS=$osn"
echo "TEMP=$temp"
'`

type rawSample struct {
	cpuPct     float64
	memPct     float64
	memTotalKB float64
	memAvailKB float64
	netRx      float64
	netTx      float64
	diskRead   float64
	diskWrite  float64
	uptimeSec  int64
	loadAvg    string
	diskUsage  string
	cores      string
	arch       string
	osName     string
	cpuTemp    string
}

func parseSampleOutput(out string) rawSample {
	var r rawSample
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		switch k {
		case "CPU":
			r.cpuPct, _ = strconv.ParseFloat(v, 64)
		case "MEM":
			fields := strings.Fields(v)
			if len(fields) >= 3 {
				r.memPct, _ = strconv.ParseFloat(fields[0], 64)
				r.memTotalKB, _ = strconv.ParseFloat(fields[1], 64)
				r.memAvailKB, _ = strconv.ParseFloat(fields[2], 64)
			}
		case "NET":
			fields := strings.Fields(v)
			if len(fields) >= 2 {
				r.netRx, _ = strconv.ParseFloat(fields[0], 64)
				r.netTx, _ = strconv.ParseFloat(fields[1], 64)
			}
		case "DSK":
			fields := strings.Fields(v)
			if len(fields) >= 2 {
				r.diskRead, _ = strconv.ParseFloat(fields[0], 64)
				r.diskWrite, _ = strconv.ParseFloat(fields[1], 64)
			}
		case "UP":
			r.uptimeSec, _ = strconv.ParseInt(v, 10, 64)
		case "LOAD":
			r.loadAvg = v
		case "DF":
			r.diskUsage = v
		case "CORES":
			r.cores = v
		case "ARCH":
			r.arch = v
		case "OS":
			r.osName = v
		case "TEMP":
			if mc, err := strconv.ParseFloat(v, 64); err == nil && mc > 0 {
				if mc > 1000 {
					mc /= 1000
				}
				r.cpuTemp = fmt.Sprintf("%.1f°C", mc)
			}
		}
	}
	return r
}

// CollectAll concurrently samples every enabled system_monitor server with a bounded worker pool.
func (s *Service) CollectAll(ctx context.Context) {
	s.collectMu.Lock()
	if s.collecting {
		s.collectMu.Unlock()
		return
	}
	s.collecting = true
	s.collectMu.Unlock()
	defer func() {
		s.collectMu.Lock()
		s.collecting = false
		s.collectMu.Unlock()
	}()

	configs, err := s.store.ListEnabledConfigsByKey(store.ConfigKeySystemMonitor)
	if err != nil {
		slog.Warn("list monitor configs failed", "err", err)
		return
	}

	unique := make(map[string]*store.ComponentConfig)
	order := make([]*store.ComponentConfig, 0, len(configs))
	for _, cfg := range configs {
		ip := sshclient.NormalizeServerIP(cfg.ServerIP)
		if ip == "" {
			continue
		}
		if _, exists := unique[ip]; exists {
			continue
		}
		cfg.ServerIP = ip
		unique[ip] = cfg
		order = append(order, cfg)
	}

	s.evictStale(unique)
	if len(order) == 0 {
		return
	}

	sem := make(chan struct{}, s.concurrency)
	var wg sync.WaitGroup
	for _, cfg := range order {
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(c *store.ComponentConfig) {
			defer wg.Done()
			defer func() { <-sem }()
			s.collectOne(ctx, c)
		}(cfg)
	}
	wg.Wait()
}

func (s *Service) evictStale(active map[string]*store.ComponentConfig) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for ip := range s.history {
		if _, ok := active[ip]; !ok {
			delete(s.history, ip)
		}
	}
	for ip := range s.current {
		if _, ok := active[ip]; !ok {
			delete(s.current, ip)
		}
	}
	for ip := range s.counters {
		if _, ok := active[ip]; !ok {
			delete(s.counters, ip)
		}
	}
}

func (s *Service) collectOne(ctx context.Context, cfg *store.ComponentConfig) {
	settings := ParseSettings(cfg.ConfigValue)
	if !settings.AnyEnabled() {
		s.cacheDisabled(cfg.ServerIP, settings)
		return
	}
	target := sshclient.Target{
		Host:       cfg.ServerIP,
		Username:   cfg.Username,
		Password:   cfg.Password,
		PrivateKey: cfg.PrivateKey,
	}
	if _, _, err := s.SampleOnce(ctx, target, settings); err != nil {
		slog.Warn("server metric sample failed", "server", cfg.ServerIP, "err", err)
		// Record an alert when SSH polling fails, throttled to once per 10 minutes
		s.recordPollFailure(cfg, err)
	}
}

func (s *Service) recordPollFailure(cfg *store.ComponentConfig, pollErr error) {
	recent, err := s.store.ListRecentInfos(cfg.UserID, cfg.ServerIP, time.Now().Add(-10*time.Minute))
	if err == nil {
		for _, item := range recent {
			if item.Component == "系统监控" && item.ErrorSummary == "SSH服务器网络异常" {
				return
			}
		}
	}
	_ = s.store.InsertInfo(&store.Information{
		UserID:           cfg.UserID,
		ServerIP:         cfg.ServerIP,
		Component:        "系统监控",
		ErrorSummary:     "SSH服务器网络异常",
		AnalysisResult:   "采集不到系统监控数据，请检查 SSH 连接、服务器网络状态以及目标主机是否可达。",
		SuggestedActions: `["检查服务器网络连通性与防火墙规则","核对 SSH 端口、用户名及密码/私钥配置","登录云控制台确认实例运行状态"]`,
		RawLog:           pollErr.Error(),
		RiskLevel:        "高",
		CreatedAt:        time.Now(),
	})
}

// SampleOnce immediately collects metrics from target and caches the snapshot in memory.
func (s *Service) SampleOnce(ctx context.Context, target sshclient.Target, settings Settings) (MetricPoint, map[string]any, error) {
	ip := sshclient.NormalizeServerIP(target.Host)
	if ip == "" {
		return MetricPoint{}, nil, fmt.Errorf("服务器地址不能为空")
	}

	probeCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()

	res, err := sshclient.Exec(probeCtx, target, singleCommandScript)
	if err != nil {
		return MetricPoint{}, nil, err
	}
	raw := parseSampleOutput(res.Output)
	now := time.Now()

	var netRxRate, netTxRate, diskReadRate, diskWriteRate float64
	s.mu.Lock()
	prev, hasPrev := s.counters[ip]
	if hasPrev {
		dt := now.Sub(prev.at).Seconds()
		if dt > 0.2 {
			if raw.netRx >= prev.netRx {
				netRxRate = round1((raw.netRx - prev.netRx) / dt)
			}
			if raw.netTx >= prev.netTx {
				netTxRate = round1((raw.netTx - prev.netTx) / dt)
			}
			if raw.diskRead >= prev.diskRead {
				diskReadRate = round1((raw.diskRead - prev.diskRead) / dt)
			}
			if raw.diskWrite >= prev.diskWrite {
				diskWriteRate = round1((raw.diskWrite - prev.diskWrite) / dt)
			}
		}
	}
	s.counters[ip] = counterSnapshot{
		netRx:     raw.netRx,
		netTx:     raw.netTx,
		diskRead:  raw.diskRead,
		diskWrite: raw.diskWrite,
		at:        now,
	}

	pt := MetricPoint{
		Time: now.Format("15:04:05"),
	}
	if settings.CPUEnabled {
		v := clamp(round1(raw.cpuPct), 0, 100)
		pt.CPUUsage = &v
	}
	if settings.MemEnabled {
		v := clamp(round1(raw.memPct), 0, 100)
		pt.MemUsage = &v
	}
	if settings.NetRxEnabled {
		v := math.Max(0, netRxRate)
		pt.NetRxBytesPerSec = &v
	}
	if settings.NetTxEnabled {
		v := math.Max(0, netTxRate)
		pt.NetTxBytesPerSec = &v
	}
	if settings.DiskReadEnabled {
		v := math.Max(0, diskReadRate)
		pt.DiskReadBytesPerSec = &v
	}
	if settings.DiskWriteEnabled {
		v := math.Max(0, diskWriteRate)
		pt.DiskWriteBytesPerSec = &v
	}

	hist := append(s.history[ip], pt)
	if len(hist) > s.maxHistory {
		hist = hist[len(hist)-s.maxHistory:]
	}
	s.history[ip] = hist

	osName := raw.osName
	if osName == "" {
		osName = "Linux"
	}
	procDesc := "Linux"
	if raw.cores != "" {
		procDesc = fmt.Sprintf("%s vCPU (%s)", raw.cores, raw.arch)
	}
	info := map[string]any{
		"os":                   osName,
		"upTime":               formatUptime(raw.uptimeSec),
		"cpuUsage":             pt.CPUUsage,
		"memUsage":             pt.MemUsage,
		"netRxBytesPerSec":     pt.NetRxBytesPerSec,
		"netTxBytesPerSec":     pt.NetTxBytesPerSec,
		"diskReadBytesPerSec":  pt.DiskReadBytesPerSec,
		"diskWriteBytesPerSec": pt.DiskWriteBytesPerSec,
		"totalMemory":          formatKB(raw.memTotalKB),
		"availableMemory":      formatKB(raw.memAvailKB),
		"processor":            procDesc,
		"loadAvg":              raw.loadAvg,
		"diskUsage":            raw.diskUsage,
		"cpuTemp":              raw.cpuTemp,
		"monitorSettings":      settings.ToMap(),
	}
	s.current[ip] = info
	s.mu.Unlock()

	return pt, info, nil
}

func (s *Service) cacheDisabled(ip string, settings Settings) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.counters, ip)
	info := map[string]any{
		"os":                   "Linux",
		"upTime":               "",
		"cpuUsage":             nil,
		"memUsage":             nil,
		"netRxBytesPerSec":     nil,
		"netTxBytesPerSec":     nil,
		"diskReadBytesPerSec":  nil,
		"diskWriteBytesPerSec": nil,
		"totalMemory":          "",
		"availableMemory":      "",
		"processor":            "Remote Server",
		"monitorSettings":      settings.ToMap(),
	}
	if prev, ok := s.current[ip]; ok {
		for _, k := range []string{"os", "upTime", "totalMemory", "availableMemory", "processor"} {
			if v, exists := prev[k]; exists {
				info[k] = v
			}
		}
	}
	s.current[ip] = info
}

func (s *Service) GetHistory(ip string) []MetricPoint {
	ip = sshclient.NormalizeServerIP(ip)
	s.mu.RLock()
	defer s.mu.RUnlock()
	src := s.history[ip]
	if len(src) == 0 {
		return []MetricPoint{}
	}
	out := make([]MetricPoint, len(src))
	copy(out, src)
	return out
}

func (s *Service) GetRealtime(ip string) map[string]any {
	ip = sshclient.NormalizeServerIP(ip)
	s.mu.RLock()
	defer s.mu.RUnlock()
	src := s.current[ip]
	if src == nil {
		return map[string]any{}
	}
	out := make(map[string]any, len(src))
	for k, v := range src {
		out[k] = v
	}
	return out
}

func (s *Service) GetMonitoredIPs(userID int64) ([]string, map[string]bool) {
	configs, err := s.store.ListUserConfigsByKey(userID, store.ConfigKeySystemMonitor)
	if err != nil {
		return []string{}, map[string]bool{}
	}
	seen := make(map[string]bool)
	enabledMap := make(map[string]bool)
	ips := make([]string, 0, len(configs))
	for _, cfg := range configs {
		ip := sshclient.NormalizeServerIP(cfg.ServerIP)
		if ip == "" || seen[ip] {
			continue
		}
		seen[ip] = true
		enabledMap[ip] = cfg.IsEnabled != 0
		ips = append(ips, ip)
	}
	return ips, enabledMap
}

func (s *Service) IntervalMs() int64 {
	return s.interval.Milliseconds()
}

// GetMetricsSummary returns recent metrics slice and aggregate stats for the Agent metrics tool & charts.
func (s *Service) GetMetricsSummary(ip, timeRange string) map[string]any {
	ip = sshclient.NormalizeServerIP(ip)
	hist := s.GetHistory(ip)
	maxPoints := pointsForRange(timeRange, s.interval)
	if maxPoints > 0 && len(hist) > maxPoints {
		hist = hist[len(hist)-maxPoints:]
	}

	var cpuSum, cpuMax, memSum, memMax float64
	var cpuN, memN int
	for _, pt := range hist {
		if pt.CPUUsage != nil {
			cpuSum += *pt.CPUUsage
			if *pt.CPUUsage > cpuMax {
				cpuMax = *pt.CPUUsage
			}
			cpuN++
		}
		if pt.MemUsage != nil {
			memSum += *pt.MemUsage
			if *pt.MemUsage > memMax {
				memMax = *pt.MemUsage
			}
			memN++
		}
	}
	avgCPU := 0.0
	if cpuN > 0 {
		avgCPU = round1(cpuSum / float64(cpuN))
	}
	avgMem := 0.0
	if memN > 0 {
		avgMem = round1(memSum / float64(memN))
	}
	return map[string]any{
		"serverIp":         ip,
		"timeRange":        timeRange,
		"sampleIntervalMs": s.interval.Milliseconds(),
		"current":          s.GetRealtime(ip),
		"history":          hist,
		"historyPoints":    len(hist),
		"summary": map[string]any{
			"avgCpu": avgCPU,
			"maxCpu": round1(cpuMax),
			"avgMem": avgMem,
			"maxMem": round1(memMax),
		},
	}
}

func pointsForRange(tr string, interval time.Duration) int {
	var dur time.Duration
	switch strings.ToLower(strings.TrimSpace(tr)) {
	case "15m":
		dur = 15 * time.Minute
	case "30m":
		dur = 30 * time.Minute
	case "1h":
		dur = time.Hour
	case "6h":
		dur = 6 * time.Hour
	case "24h":
		dur = 24 * time.Hour
	default:
		dur = time.Hour
	}
	if interval <= 0 {
		interval = 30 * time.Second
	}
	n := int(dur / interval)
	if n < 10 {
		n = 10
	}
	return n
}

func formatKB(kb float64) string {
	if kb <= 0 {
		return ""
	}
	gb := kb / (1024 * 1024)
	if gb >= 1 {
		return fmt.Sprintf("%.1fGi", gb)
	}
	return fmt.Sprintf("%.0fMi", kb/1024)
}

func formatUptime(sec int64) string {
	if sec <= 0 {
		return ""
	}
	days := sec / 86400
	hours := (sec % 86400) / 3600
	mins := (sec % 3600) / 60
	var parts []string
	if days > 0 {
		parts = append(parts, fmt.Sprintf("%d天", days))
	}
	if hours > 0 {
		parts = append(parts, fmt.Sprintf("%d小时", hours))
	}
	if mins > 0 || len(parts) == 0 {
		parts = append(parts, fmt.Sprintf("%d分钟", mins))
	}
	return "up " + strings.Join(parts, " ")
}

func round1(v float64) float64 {
	return math.Round(v*10) / 10
}

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
