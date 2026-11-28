package llm

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	maxRAGRunes    = 6000
	defaultRAGSeed = `# Linshu-Ops 运维知识库 (RAG)

## 常见排障原则
- 先只读排查（系统负载、内存、磁盘、服务状态、最近日志），再执行变更。
- 涉及重启服务、修改配置或删除文件前，务必先评估影响面并保留备份。
- Docker 项目优先用 docker ps / docker logs --tail 200 排查；systemd 服务优先用 systemctl status / journalctl -u 排查。
`
)

// RAGStore manages the externalized Markdown knowledge file (info.md).
type RAGStore struct {
	path string
	mu   sync.RWMutex
}

func NewRAGStore(path string) *RAGStore {
	r := &RAGStore{path: path}
	r.ensureSeeded()
	return r
}

func (r *RAGStore) Path() string {
	return r.path
}

func (r *RAGStore) ensureSeeded() {
	if strings.TrimSpace(r.path) == "" {
		return
	}
	if dir := filepath.Dir(r.path); dir != "" && dir != "." {
		_ = os.MkdirAll(dir, 0o755)
	}
	if info, err := os.Stat(r.path); err == nil && info.Size() > 0 {
		return
	}
	_ = os.WriteFile(r.path, []byte(defaultRAGSeed), 0o644)
}

func (r *RAGStore) Read() string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	b, err := os.ReadFile(r.path)
	if err != nil {
		return ""
	}
	text := strings.TrimSpace(string(b))
	runes := []rune(text)
	if len(runes) > maxRAGRunes {
		return string(runes[:maxRAGRunes])
	}
	return text
}

func (r *RAGStore) AppendSummary(content string) error {
	content = strings.TrimSpace(content)
	if content == "" {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensureSeeded()
	f, err := os.OpenFile(r.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	block := fmt.Sprintf("\n\n## 自动经验沉淀 (%s)\n%s\n", time.Now().Format("2006-01-02"), content)
	_, err = f.WriteString(block)
	return err
}
