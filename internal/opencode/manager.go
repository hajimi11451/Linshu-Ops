package opencode

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/hajimi11451/Linshu-Ops/internal/config"
)

// Status reports live telemetry of the on-demand opencode serve sidecar.
type Status struct {
	Enabled     bool   `json:"enabled"`
	Available   bool   `json:"available"`
	Running     bool   `json:"running"`
	BinaryPath  string `json:"binaryPath,omitempty"`
	PID         int    `json:"pid,omitempty"`
	RSSMB       int    `json:"rssMb"`
	ActiveRuns  int    `json:"activeRuns"`
	IdleSeconds int    `json:"idleSeconds"`
	IdleMaxSec  int    `json:"idleMaxSeconds"`
	MaxRSSMB    int    `json:"maxRssMb"`
}

// Manager supervises one shared, lazily-started `opencode serve` process with
// isolated XDG directories, automatic idle shutdown, and RSS watchdog recycling.
type Manager struct {
	cfg            *config.Config
	mcpToken       string
	serverPassword string
	binaryPath     string

	mu         sync.Mutex
	cmd        *exec.Cmd
	pid        int
	activeRuns int
	lastUsedAt time.Time
	stopCh     chan struct{}
}

func NewManager(cfg *config.Config) *Manager {
	bin := resolveBinary(cfg.OpenCodeBinary)
	m := &Manager{
		cfg:            cfg,
		mcpToken:       randomToken(32),
		serverPassword: randomToken(32),
		binaryPath:     bin,
		stopCh:         make(chan struct{}),
	}
	return m
}

func resolveBinary(configured string) string {
	candidates := []string{
		strings.TrimSpace(configured),
		"/mnt/storage/workspace/linshu-ops/bin/opencode",
		"/home/xiangyu/.opencode/bin/opencode",
		"/usr/local/bin/opencode",
	}
	for _, cand := range candidates {
		if cand == "" {
			continue
		}
		if p, err := exec.LookPath(cand); err == nil {
			return p
		}
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			return cand
		}
	}
	return ""
}

func (m *Manager) MCPToken() string       { return m.mcpToken }
func (m *Manager) ServerPassword() string { return m.serverPassword }
func (m *Manager) BaseURL() string        { return fmt.Sprintf("http://127.0.0.1:%d", m.cfg.OpenCodePort) }
func (m *Manager) Available() bool        { return m.cfg.OpenCodeEnabled && m.binaryPath != "" }

// UpdateLLMConfig updates the LLM endpoint/key/model used by OpenCode and recycles an idle daemon
// so the next on-demand OpenCode run immediately picks up the newly selected AI provider.
func (m *Manager) UpdateLLMConfig(baseURL, apiKey, agentModel string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cfg.LLMBaseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	m.cfg.LLMAPIKey = strings.TrimSpace(apiKey)
	if strings.TrimSpace(agentModel) != "" {
		m.cfg.LLMAgentModel = strings.TrimSpace(agentModel)
	}
	if m.cmd != nil && m.pid > 0 && m.activeRuns == 0 {
		slog.Info("recycling idle opencode serve to apply updated AI provider")
		m.stopLocked()
	}
}

// StartReaper runs background idle-reclaim and RSS-watchdog ticks until ctx is canceled.
func (m *Manager) StartReaper(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				m.Stop()
				return
			case <-m.stopCh:
				return
			case <-ticker.C:
				m.reapIfIdleOrBloated()
			}
		}
	}()
}

func (m *Manager) reapIfIdleOrBloated() {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.cmd == nil || m.pid == 0 || m.activeRuns > 0 {
		return
	}
	if !m.lastUsedAt.IsZero() && time.Since(m.lastUsedAt) >= m.cfg.OpenCodeIdleTimeout {
		slog.Info("opencode idle timeout reached; stopping to reclaim RAM", "pid", m.pid, "idle", time.Since(m.lastUsedAt).Round(time.Second))
		m.stopLocked()
		return
	}
	if rss := readProcessRSSMB(m.pid); rss > m.cfg.OpenCodeMaxRSSMB {
		slog.Warn("opencode idle RSS exceeded cap; recycling process", "pid", m.pid, "rssMb", rss, "maxRssMb", m.cfg.OpenCodeMaxRSSMB)
		m.stopLocked()
	}
}

// Acquire increments activeRuns, starts `opencode serve` lazily if needed, and returns a release func.
func (m *Manager) Acquire(ctx context.Context) (func(), error) {
	if !m.cfg.OpenCodeEnabled {
		return nil, errors.New("OpenCode 引擎未启用（OPENCODE_ENABLED=false）")
	}
	if m.binaryPath == "" {
		m.binaryPath = resolveBinary(m.cfg.OpenCodeBinary)
		if m.binaryPath == "" {
			return nil, errors.New("未找到 opencode 可执行文件，请检查 OPENCODE_BIN 配置")
		}
	}

	m.mu.Lock()
	m.activeRuns++
	m.lastUsedAt = time.Now()
	needStart := m.cmd == nil || m.pid == 0
	m.mu.Unlock()

	release := func() {
		m.mu.Lock()
		if m.activeRuns > 0 {
			m.activeRuns--
		}
		m.lastUsedAt = time.Now()
		m.mu.Unlock()
	}

	if needStart {
		if err := m.ensureStarted(ctx); err != nil {
			release()
			return nil, err
		}
	} else if !m.isHealthy() {
		if err := m.ensureStarted(ctx); err != nil {
			release()
			return nil, err
		}
	}
	return release, nil
}

func (m *Manager) ensureStarted(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.cmd != nil && m.pid > 0 && m.isHealthy() {
		return nil
	}
	if m.cmd != nil {
		m.stopLocked()
	}

	if err := m.writeConfigFiles(); err != nil {
		return fmt.Errorf("prepare opencode config: %w", err)
	}

	xdgRoot := filepath.Join(m.cfg.OpenCodeDataDir, "xdg")
	workRoot := filepath.Join(m.cfg.OpenCodeDataDir, "workspaces")
	_ = os.MkdirAll(workRoot, 0o755)

	cmd := exec.Command(
		m.binaryPath,
		"serve",
		"--hostname", "127.0.0.1",
		"--port", strconv.Itoa(m.cfg.OpenCodePort),
	)
	cmd.Dir = workRoot
	cmd.Env = append(os.Environ(),
		"XDG_DATA_HOME="+filepath.Join(xdgRoot, "data"),
		"XDG_CONFIG_HOME="+filepath.Join(xdgRoot, "config"),
		"XDG_CACHE_HOME="+filepath.Join(xdgRoot, "cache"),
		"XDG_STATE_HOME="+filepath.Join(xdgRoot, "state"),
		"OPENCODE_SERVER_PASSWORD="+m.serverPassword,
		"DEEPSEEK_API_KEY="+m.cfg.LLMAPIKey,
	)

	logPath := filepath.Join(m.cfg.OpenCodeDataDir, "opencode-serve.log")
	if logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644); err == nil {
		cmd.Stdout = logFile
		cmd.Stderr = logFile
	}

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start opencode serve: %w", err)
	}
	m.cmd = cmd
	m.pid = cmd.Process.Pid
	m.lastUsedAt = time.Now()
	slog.Info("started on-demand opencode serve", "pid", m.pid, "port", m.cfg.OpenCodePort)

	go func(c *exec.Cmd, p int) {
		_ = c.Wait()
		m.mu.Lock()
		if m.pid == p {
			m.cmd = nil
			m.pid = 0
		}
		m.mu.Unlock()
		slog.Info("opencode serve exited", "pid", p)
	}(cmd, m.pid)

	// Wait until /api/session responds with 200 (allow up to 25s for first-boot SQLite migrations on ARM64 HDD)
	deadline := time.Now().Add(25 * time.Second)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if m.isHealthy() {
			return nil
		}
		time.Sleep(400 * time.Millisecond)
	}
	m.stopLocked()
	return errors.New("opencode serve 启动超时，请查看 opencode-serve.log")
}

func (m *Manager) writeConfigFiles() error {
	xdgRoot := filepath.Join(m.cfg.OpenCodeDataDir, "xdg")
	for _, sub := range []string{"data", "cache", "state", filepath.Join("config", "opencode")} {
		if err := os.MkdirAll(filepath.Join(xdgRoot, sub), 0o755); err != nil {
			return err
		}
	}

	modelID := strings.TrimSpace(m.cfg.LLMAgentModel)
	if modelID == "" {
		modelID = strings.TrimSpace(m.cfg.LLMModel)
	}
	if modelID == "" {
		modelID = "deepseek-flash"
	}

	baseURL := strings.TrimRight(strings.TrimSpace(m.cfg.LLMBaseURL), "/")
	isOfficialDeepSeek := baseURL == "" || strings.Contains(strings.ToLower(baseURL), "api.deepseek.com")

	mcpURL := fmt.Sprintf("http://127.0.0.1:%d/internal/mcp", m.cfg.ServerPort)
	cfgDoc := map[string]any{
		"lsp": false,
		"mcp": map[string]any{
			"servers": map[string]any{
				"linshu_ops": map[string]any{
					"type": "remote",
					"url":  mcpURL,
					"headers": map[string]string{
						"Authorization": "Bearer " + m.mcpToken,
					},
				},
			},
		},
		"permission": map[string]any{
			"bash":               "deny",
			"webfetch":           "deny",
			"external_directory": "deny",
			"edit":               "deny",
			"write":              "deny",
		},
	}

	if isOfficialDeepSeek {
		if !strings.Contains(modelID, "/") {
			modelID = "deepseek/" + modelID
		}
		cfgDoc["model"] = modelID
	} else {
		rawModel := strings.TrimPrefix(modelID, "custom/")
		compatURL := strings.TrimSuffix(baseURL, "/chat/completions")
		cfgDoc["model"] = "custom/" + rawModel
		cfgDoc["provider"] = map[string]any{
			"custom": map[string]any{
				"npm":  "@ai-sdk/openai-compatible",
				"name": "Linshu Custom Provider",
				"options": map[string]any{
					"baseURL": compatURL,
					"apiKey":  m.cfg.LLMAPIKey,
				},
				"models": map[string]any{
					rawModel: map[string]any{"name": rawModel},
				},
			},
		}
	}

	b, err := json.MarshalIndent(cfgDoc, "", "  ")
	if err != nil {
		return err
	}
	cfgPath := filepath.Join(xdgRoot, "config", "opencode", "opencode.json")
	return os.WriteFile(cfgPath, b, 0o600)
}

func (m *Manager) isHealthy() bool {
	req, err := http.NewRequest(http.MethodGet, m.BaseURL()+"/api/session", nil)
	if err != nil {
		return false
	}
	req.SetBasicAuth("opencode", m.serverPassword)
	hc := &http.Client{Timeout: 4 * time.Second}
	resp, err := hc.Do(req)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

// Stop immediately shuts down the on-demand opencode serve process if running.
func (m *Manager) Stop() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stopLocked()
}

func (m *Manager) stopLocked() {
	if m.cmd == nil || m.cmd.Process == nil {
		m.cmd = nil
		m.pid = 0
		return
	}
	proc := m.cmd.Process
	if runtime.GOOS == "windows" {
		_ = proc.Kill()
	} else {
		_ = proc.Signal(syscall.SIGTERM)
		time.AfterFunc(3*time.Second, func() {
			_ = proc.Kill()
		})
	}
	m.cmd = nil
	m.pid = 0
}

// Status returns current status and live RSS memory of the OpenCode sidecar.
func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := Status{
		Enabled:    m.cfg.OpenCodeEnabled,
		Available:  m.cfg.OpenCodeEnabled && m.binaryPath != "",
		Running:    m.cmd != nil && m.pid > 0,
		BinaryPath: m.binaryPath,
		PID:        m.pid,
		ActiveRuns: m.activeRuns,
		IdleMaxSec: int(m.cfg.OpenCodeIdleTimeout.Seconds()),
		MaxRSSMB:   m.cfg.OpenCodeMaxRSSMB,
	}
	if st.Running {
		st.RSSMB = readProcessRSSMB(m.pid)
		if !m.lastUsedAt.IsZero() && m.activeRuns == 0 {
			st.IdleSeconds = int(time.Since(m.lastUsedAt).Seconds())
		}
	}
	return st
}

func readProcessRSSMB(pid int) int {
	if pid <= 0 || runtime.GOOS != "linux" {
		return 0
	}
	f, err := os.Open(fmt.Sprintf("/proc/%d/status", pid))
	if err != nil {
		return 0
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "VmRSS:") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				kb, _ := strconv.Atoi(fields[1])
				return kb / 1024
			}
		}
	}
	return 0
}

func randomToken(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}
