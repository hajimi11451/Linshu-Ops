package workspace

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/hajimi11451/Linshu-Ops/internal/sshclient"
	"github.com/hajimi11451/Linshu-Ops/internal/store"
)

var (
	unsafeServerChars = regexp.MustCompile(`[^a-zA-Z0-9._-]+`)
	safeNoteName      = regexp.MustCompile(`^[a-zA-Z0-9\p{Han}._-]{1,80}$`)
)

// NoteFile summarizes one troubleshooting note inside a server's isolated notes/ directory.
type NoteFile struct {
	Name      string    `json:"name"`
	Size      int64     `json:"size"`
	UpdatedAt time.Time `json:"updatedAt"`
	Content   string    `json:"content,omitempty"`
}

// Manager creates and maintains strictly isolated per-(user, server) workspaces.
type Manager struct {
	rootDir string
	store   *store.Store
}

func NewManager(openCodeDataDir string, st *store.Store) *Manager {
	return &Manager{
		rootDir: filepath.Join(openCodeDataDir, "workspaces"),
		store:   st,
	}
}

// SanitizeServerKey converts "186.244.238.93:9178" -> "186.244.238.93_9178" safely.
func SanitizeServerKey(serverIP string) string {
	norm := sshclient.NormalizeServerIP(serverIP)
	if norm == "" {
		return "default"
	}
	s := strings.ReplaceAll(norm, ":", "_")
	s = unsafeServerChars.ReplaceAllString(s, "_")
	s = strings.Trim(s, "._-")
	if s == "" || s == "." || s == ".." {
		return "server"
	}
	return s
}

// DirFor returns the deterministic absolute workspace directory for (userID, serverIP).
func (m *Manager) DirFor(userID int64, serverIP string) string {
	dir := filepath.Join(m.rootDir, fmt.Sprintf("u_%d", userID), SanitizeServerKey(serverIP))
	if abs, err := filepath.Abs(dir); err == nil {
		return abs
	}
	return dir
}

// EnsureWorkspace creates the isolated server workspace, notes/ subdir, non-sensitive server.json, and AGENTS.md.
func (m *Manager) EnsureWorkspace(userID int64, serverIP string, realtime map[string]any) (string, error) {
	normIP := sshclient.NormalizeServerIP(serverIP)
	if normIP == "" {
		return "", errors.New("serverIp 不能为空")
	}

	wsDir := m.DirFor(userID, normIP)
	notesDir := filepath.Join(wsDir, "notes")
	if err := os.MkdirAll(notesDir, 0o755); err != nil {
		return "", fmt.Errorf("create server workspace: %w", err)
	}

	// Collect non-sensitive metadata strictly for THIS user and THIS server
	var logSources []map[string]any
	if m.store != nil {
		if configs, err := m.store.ListUserConfigsByKey(userID, store.ConfigKeyErrorLogPath); err == nil {
			for _, cfg := range configs {
				if sshclient.NormalizeServerIP(cfg.ServerIP) == normIP {
					logSources = append(logSources, map[string]any{
						"component": cfg.Component,
						"logPath":   cfg.ConfigValue,
						"useSudo":   cfg.UseSudo,
						"enabled":   cfg.IsEnabled != 0,
					})
				}
			}
		}
	}

	var recentAlerts []map[string]any
	if m.store != nil {
		if infos, err := m.store.ListRecentInfos(userID, normIP, time.Now().Add(-24*time.Hour)); err == nil {
			limit := len(infos)
			if limit > 8 {
				limit = 8
			}
			for _, info := range infos[:limit] {
				recentAlerts = append(recentAlerts, map[string]any{
					"time":      info.CreatedAt.Format("2006-01-02 15:04:05"),
					"component": info.Component,
					"riskLevel": info.RiskLevel,
					"summary":   info.ErrorSummary,
				})
			}
		}
	}

	serverAlias := ""
	if m.store != nil {
		serverAlias = m.store.GetServerAlias(userID, normIP)
	}

	// Non-sensitive server.json (NEVER includes passwords or private keys)
	meta := map[string]any{
		"serverIp":     normIP,
		"serverAlias":  serverAlias,
		"workspaceDir": wsDir,
		"updatedAt":    time.Now().Format(time.RFC3339),
		"os":           realtime["os"],
		"processor":    realtime["processor"],
		"totalMemory":  realtime["totalMemory"],
		"diskUsage":    realtime["diskUsage"],
		"logSources":   logSources,
		"recentAlerts": recentAlerts,
	}
	if b, err := json.MarshalIndent(meta, "", "  "); err == nil {
		_ = os.WriteFile(filepath.Join(wsDir, "server.json"), b, 0o644)
	}

	agentsMD := buildAgentsMD(normIP, serverAlias, realtime, logSources, recentAlerts)
	if err := os.WriteFile(filepath.Join(wsDir, "AGENTS.md"), []byte(agentsMD), 0o644); err != nil {
		return "", fmt.Errorf("write AGENTS.md: %w", err)
	}
	return wsDir, nil
}

func buildAgentsMD(serverIP, serverAlias string, realtime map[string]any, logSources, recentAlerts []map[string]any) string {
	label := store.FormatServerLabel(serverIP, serverAlias)
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("# 服务器隔离工作区：%s\n\n", label))
	sb.WriteString("你正在 **Linshu-Ops v2** 隔离运维沙箱中，专门负责目标 Linux 服务器 **`" + label + "`** 的巡检、日志分析与故障排查。\n\n")
	sb.WriteString("## 严格隔离与工具规则\n")
	sb.WriteString("- 你只能使用 `linshu_ops` MCP 提供的受控运维工具（`linshu_get_metrics`、`linshu_read_log`、`linshu_exec`、`linshu_list_notes`、`linshu_read_note`、`linshu_save_note`）操作本服务器。\n")
	sb.WriteString("- 禁止尝试访问其他服务器目录或 HomeNAS 宿主系统文件。\n")
	sb.WriteString("- 如发现有价值的故障根因、配置路径或排查经验，可用 `linshu_save_note` 记录到本服务器专属 `notes/` 目录，方便后续会话延续上下文。\n")
	sb.WriteString("- 若 `linshu_exec` 返回 `APPROVAL_REQUIRED`，说明当前处于「人工判断」模式或命中高危命令护栏，请立即停止重复尝试，清晰说明待确认的命令与原因并等待用户点击确认。\n\n")

	if len(realtime) > 0 {
		sb.WriteString("## 当前主机概况\n")
		if v, ok := realtime["os"]; ok && fmt.Sprint(v) != "" {
			sb.WriteString(fmt.Sprintf("- 操作系统：%v\n", v))
		}
		if v, ok := realtime["processor"]; ok && fmt.Sprint(v) != "" {
			sb.WriteString(fmt.Sprintf("- 处理器：%v\n", v))
		}
		if v, ok := realtime["totalMemory"]; ok && fmt.Sprint(v) != "" {
			sb.WriteString(fmt.Sprintf("- 内存：总计 %v（可用 %v）\n", v, realtime["availableMemory"]))
		}
		if v, ok := realtime["diskUsage"]; ok && fmt.Sprint(v) != "" {
			sb.WriteString(fmt.Sprintf("- 根分区磁盘：%v\n", v))
		}
		sb.WriteString("\n")
	}

	if len(logSources) > 0 {
		sb.WriteString("## 本机已配置项目/组件日志源\n")
		for _, ls := range logSources {
			sb.WriteString(fmt.Sprintf("- **%v**：`%v` (sudo=%v)\n", ls["component"], ls["logPath"], ls["useSudo"]))
		}
		sb.WriteString("\n")
	}

	if len(recentAlerts) > 0 {
		sb.WriteString("## 近 24 小时告警摘要\n")
		for _, a := range recentAlerts {
			sb.WriteString(fmt.Sprintf("- [%v][%v] %v：%v\n", a["time"], a["riskLevel"], a["component"], a["summary"]))
		}
		sb.WriteString("\n")
	}
	return sb.String()
}

// ---- Isolated per-server notes/ operations (strict path traversal defense) ----

func (m *Manager) resolveNotePath(wsDir, filename string) (string, string, error) {
	name := strings.TrimSpace(filename)
	name = strings.TrimPrefix(name, "notes/")
	name = strings.TrimPrefix(name, "./notes/")
	if name == "" {
		return "", "", errors.New("笔记文件名不能为空")
	}
	if !strings.HasSuffix(strings.ToLower(name), ".md") && !strings.HasSuffix(strings.ToLower(name), ".txt") {
		name += ".md"
	}
	if !safeNoteName.MatchString(name) || strings.Contains(name, "..") || strings.ContainsAny(name, `/\`) {
		return "", "", errors.New("非法的笔记文件名（仅允许字母、数字、中文、._-，禁止路径穿越）")
	}
	notesDir := filepath.Join(wsDir, "notes")
	if err := os.MkdirAll(notesDir, 0o755); err != nil {
		return "", "", err
	}
	full := filepath.Join(notesDir, name)
	absNotes, _ := filepath.Abs(notesDir)
	absFull, _ := filepath.Abs(full)
	if !strings.HasPrefix(absFull, absNotes+string(os.PathSeparator)) {
		return "", "", errors.New("拒绝访问工作区 notes/ 之外的路径")
	}
	return absFull, name, nil
}

func (m *Manager) ListNotes(wsDir string) ([]NoteFile, error) {
	notesDir := filepath.Join(wsDir, "notes")
	entries, err := os.ReadDir(notesDir)
	if err != nil {
		if os.IsNotExist(err) {
			return []NoteFile{}, nil
		}
		return nil, err
	}
	out := make([]NoteFile, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, NoteFile{
			Name:      e.Name(),
			Size:      info.Size(),
			UpdatedAt: info.ModTime(),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt.After(out[j].UpdatedAt) })
	return out, nil
}

func (m *Manager) ReadNote(wsDir, filename string) (NoteFile, error) {
	full, name, err := m.resolveNotePath(wsDir, filename)
	if err != nil {
		return NoteFile{}, err
	}
	b, err := os.ReadFile(full)
	if err != nil {
		return NoteFile{}, err
	}
	info, _ := os.Stat(full)
	var mod time.Time
	var sz int64
	if info != nil {
		mod = info.ModTime()
		sz = info.Size()
	}
	return NoteFile{Name: name, Size: sz, UpdatedAt: mod, Content: string(b)}, nil
}

func (m *Manager) SaveNote(wsDir, filename, content string) (NoteFile, error) {
	full, name, err := m.resolveNotePath(wsDir, filename)
	if err != nil {
		return NoteFile{}, err
	}
	if len(content) > 256*1024 {
		return NoteFile{}, errors.New("单篇笔记内容不能超过 256KB")
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		return NoteFile{}, err
	}
	return NoteFile{
		Name:      name,
		Size:      int64(len(content)),
		UpdatedAt: time.Now(),
		Content:   content,
	}, nil
}
