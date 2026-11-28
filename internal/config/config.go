package config

import (
	"bufio"
	"crypto/rand"
	"encoding/base64"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Config holds all runtime settings for Linshu-Ops v2.
type Config struct {
	ServerHost string
	ServerPort int

	DataDir     string
	DBPath      string
	RAGFilePath string
	LogLevel    string

	JWTSecret     string
	JWTTTL        time.Duration
	JWTCookieName string
	EncryptionKey string

	LLMBaseURL    string
	LLMAPIKey     string
	LLMModel      string
	LLMAgentModel string
	LLMTimeout    time.Duration

	MonitorInterval      time.Duration
	MonitorConcurrency   int
	MonitorHistoryPoints int

	DiagnosisInterval    time.Duration
	DiagnosisConcurrency int

	AlertCheckInterval time.Duration
	AlertCooldown      time.Duration

	MailHost     string
	MailPort     int
	MailUsername string
	MailPassword string
	MailFrom     string

	OneBotAPIURL      string
	OneBotAccessToken string
	OneBotTargetQQ    string

	AlertWebhookURL string

	OpenCodeEnabled      bool
	OpenCodeBinary       string
	OpenCodeDataDir      string
	OpenCodePort         int
	OpenCodeIdleTimeout  time.Duration
	OpenCodeMaxRSSMB     int
	OpenCodeDefaultMode string // "native" | "opencode"
	DefaultApprovalMode string // "manual" | "auto"

	ExternalMCPToken string
	ExternalMCPUser  string
}

// Load reads optional .env file and environment variables into Config.
func Load() *Config {
	loadDotEnv(".env")

	dataDir := getEnv("DATA_DIR", "./data")
	dbPath := getEnv("DB_PATH", filepath.Join(dataDir, "linshu.db"))
	ragPath := getEnv("RAG_FILE_PATH", filepath.Join(dataDir, "info.md"))

	jwtSecret := getEnv("JWT_SECRET", "")
	if jwtSecret == "" || strings.HasPrefix(jwtSecret, "changeme") {
		jwtSecret = randomBase64(48)
		slog.Warn("JWT_SECRET not configured; generated ephemeral secret for this session")
	}

	encKey := getEnv("ENCRYPTION_KEY", "")
	if encKey == "" || strings.HasPrefix(encKey, "changeme") {
		encKey = randomBase64(32)
		slog.Warn("ENCRYPTION_KEY not configured; generated ephemeral key (stored credentials will not survive restart)")
	}

	llmModel := getEnv("LLM_MODEL", "deepseek-flash")
	llmAgentModel := getEnv("LLM_AGENT_MODEL", llmModel)

	mailUser := getEnv("MAIL_USERNAME", "")
	mailFrom := getEnv("MAIL_FROM", mailUser)

	return &Config{
		ServerHost: getEnv("SERVER_HOST", "0.0.0.0"),
		ServerPort: getEnvInt("SERVER_PORT", 9003),

		DataDir:     dataDir,
		DBPath:      dbPath,
		RAGFilePath: ragPath,
		LogLevel:    strings.ToLower(getEnv("LOG_LEVEL", "info")),

		JWTSecret:     jwtSecret,
		JWTTTL:        time.Duration(getEnvInt("JWT_TTL_HOURS", 168)) * time.Hour,
		JWTCookieName: getEnv("JWT_COOKIE_NAME", "linshu_token"),
		EncryptionKey: encKey,

		LLMBaseURL:    strings.TrimRight(getEnv("LLM_BASE_URL", "https://api.deepseek.com"), "/"),
		LLMAPIKey:     getEnv("LLM_API_KEY", ""),
		LLMModel:      llmModel,
		LLMAgentModel: llmAgentModel,
		LLMTimeout:    time.Duration(getEnvInt("LLM_TIMEOUT_SECONDS", 90)) * time.Second,

		MonitorInterval:      time.Duration(maxInt(getEnvInt("MONITOR_INTERVAL_SECONDS", 30), 10)) * time.Second,
		MonitorConcurrency:   maxInt(getEnvInt("MONITOR_CONCURRENCY", 6), 1),
		MonitorHistoryPoints: maxInt(getEnvInt("MONITOR_HISTORY_POINTS", 720), 60),

		DiagnosisInterval:    time.Duration(maxInt(getEnvInt("DIAGNOSIS_INTERVAL_MINUTES", 10), 1)) * time.Minute,
		DiagnosisConcurrency: maxInt(getEnvInt("DIAGNOSIS_CONCURRENCY", 4), 1),

		AlertCheckInterval: time.Duration(maxInt(getEnvInt("ALERT_CHECK_INTERVAL_SECONDS", 120), 30)) * time.Second,
		AlertCooldown:      time.Duration(maxInt(getEnvInt("ALERT_COOLDOWN_MINUTES", 30), 1)) * time.Minute,

		MailHost:     getEnv("MAIL_HOST", "smtp.qq.com"),
		MailPort:     getEnvInt("MAIL_PORT", 465),
		MailUsername: mailUser,
		MailPassword: getEnv("MAIL_PASSWORD", ""),
		MailFrom:     mailFrom,

		OneBotAPIURL:      strings.TrimRight(getEnv("ONEBOT_API_URL", ""), "/"),
		OneBotAccessToken: getEnv("ONEBOT_ACCESS_TOKEN", ""),
		OneBotTargetQQ:    getEnv("ONEBOT_TARGET_QQ", ""),

		AlertWebhookURL: strings.TrimSpace(getEnv("ALERT_WEBHOOK_URL", "")),

		OpenCodeEnabled:     getEnvBool("OPENCODE_ENABLED", true),
		OpenCodeBinary:      getEnv("OPENCODE_BIN", "opencode"),
		OpenCodeDataDir:     getEnv("OPENCODE_DATA_DIR", filepath.Join(dataDir, "opencode")),
		OpenCodePort:        getEnvInt("OPENCODE_PORT", 14096),
		OpenCodeIdleTimeout: time.Duration(maxInt(getEnvInt("OPENCODE_IDLE_MINUTES", 10), 1)) * time.Minute,
		OpenCodeMaxRSSMB:    maxInt(getEnvInt("OPENCODE_MAX_RSS_MB", 400), 200),
		OpenCodeDefaultMode: strings.ToLower(getEnv("OPENCODE_DEFAULT_MODE", "native")),
		DefaultApprovalMode: strings.ToLower(getEnv("DEFAULT_APPROVAL_MODE", "manual")),

		ExternalMCPToken: strings.TrimSpace(getEnv("EXTERNAL_MCP_TOKEN", "")),
		ExternalMCPUser:  strings.TrimSpace(getEnv("EXTERNAL_MCP_USER", "")),
	}
}

func loadDotEnv(path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "export ") {
			line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
		}
		idx := strings.IndexByte(line, '=')
		if idx <= 0 {
			continue
		}
		key := strings.TrimSpace(line[:idx])
		val := strings.TrimSpace(line[idx+1:])
		if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
			val = val[1 : len(val)-1]
		}
		if _, exists := os.LookupEnv(key); !exists {
			_ = os.Setenv(key, val)
		}
	}
}

func getEnv(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok && strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	return fallback
}

func getEnvInt(key string, fallback int) int {
	v := getEnv(key, "")
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return fallback
	}
	return n
}

func getEnvBool(key string, fallback bool) bool {
	v := strings.ToLower(getEnv(key, ""))
	if v == "" {
		return fallback
	}
	switch v {
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		return fallback
	}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func randomBase64(n int) string {
	buf := make([]byte, n)
	_, _ = rand.Read(buf)
	return base64.StdEncoding.EncodeToString(buf)
}
