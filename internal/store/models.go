package store

import "time"

const (
	ConfigKeySystemMonitor = "system_monitor"
	ConfigKeyErrorLogPath  = "error_log_path"
)

// User maps to the users table (replaces v1 userlogin).
type User struct {
	ID           int64     `json:"id"`
	Username     string    `json:"username"`
	Email        string    `json:"email"`
	QQTarget     string    `json:"qqTarget"`
	WebhookURL   string    `json:"webhookUrl"`
	PasswordHash string    `json:"-"`
	CreatedAt    time.Time `json:"createdAt"`
}

// ComponentConfig maps to component_configs (replaces v1 componentconfig).
// JSON field names intentionally remain compatible with the Vue 3 frontend.
type ComponentConfig struct {
	ID              int64     `json:"id"`
	UserID          int64     `json:"userId"`
	ServerIP        string    `json:"serverIp"`
	ServerAlias     string    `json:"serverAlias,omitempty"`
	Username        string    `json:"username"`
	Password        string    `json:"password"`
	PrivateKey      string    `json:"privateKey,omitempty"`
	UseSudo         bool      `json:"useSudo"`
	Component       string    `json:"component"`
	ConfigKey       string    `json:"configKey"`
	ConfigValue     string    `json:"configValue"`
	IsVerified      int       `json:"isVerified"`
	IsEnabled       int       `json:"isEnabled"`
	LastLogHash     string    `json:"-"`
	UpdatedAt       time.Time `json:"updatedAt"`
	AppUsername     string    `json:"appUsername,omitempty"`
	CPUEnabled      *bool     `json:"cpuEnabled,omitempty"`
	MemEnabled      *bool     `json:"memEnabled,omitempty"`
	NetRxEnabled    *bool     `json:"netRxEnabled,omitempty"`
	NetTxEnabled    *bool     `json:"netTxEnabled,omitempty"`
	DiskReadEnabled *bool     `json:"diskReadEnabled,omitempty"`
	DiskWriteEnabled *bool    `json:"diskWriteEnabled,omitempty"`
}

// Information maps to informations (replaces v1 information).
type Information struct {
	ID               int64     `json:"id"`
	UserID           int64     `json:"userId"`
	ServerIP         string    `json:"serverIp"`
	ServerAlias      string    `json:"serverAlias,omitempty"`
	Component        string    `json:"component"`
	ErrorSummary     string    `json:"errorSummary"`
	AnalysisResult   string    `json:"analysisResult"`
	SuggestedActions string    `json:"suggestedActions"`
	RawLog           string    `json:"rawLog"`
	RiskLevel        string    `json:"riskLevel"`
	CreatedAt        time.Time `json:"createdAt"`
}

// UserProcess maps to user_processes (replaces v1 userprocess).
type UserProcess struct {
	ID            int64     `json:"id"`
	UserID        int64     `json:"userId"`
	ServerIP      string    `json:"serverIp"`
	ServerAlias   string    `json:"serverAlias,omitempty"`
	Component     string    `json:"component"`
	ProblemLog    string    `json:"problemLog"`
	ProcessMethod string    `json:"processMethod"`
	ProcessTime   time.Time `json:"processTime"`
}

// InfoFilter filters inspection alerts.
type InfoFilter struct {
	UserID       int64
	ID           int64
	ServerIP     string
	Component    string
	ErrorSummary string
	RiskLevel    string
	StartTime    *time.Time
	EndTime      *time.Time
}

// ProcessFilter filters user remediation records.
type ProcessFilter struct {
	UserID        int64
	ServerIP      string
	Component     string
	ProcessMethod string
	StartTime     *time.Time
	EndTime       *time.Time
}
