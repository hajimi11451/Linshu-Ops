package store

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/hajimi11451/Linshu-Ops/internal/crypto"
	_ "modernc.org/sqlite"
)

const timeLayout = "2006-01-02T15:04:05"

// Store wraps SQLite persistence with transparent credential encryption.
type Store struct {
	db     *sql.DB
	cipher *crypto.Cipher
}

// Open initializes the SQLite database file, configures safe pragmas, and applies schema migrations.
func Open(dbPath string, cipher *crypto.Cipher) (*Store, error) {
	if dbPath != ":memory:" {
		if dir := filepath.Dir(dbPath); dir != "" && dir != "." {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return nil, fmt.Errorf("create db dir: %w", err)
			}
		}
	}

	dsn := dbPath
	if !strings.Contains(dsn, "?") && dbPath != ":memory:" {
		dsn += "?_pragma=busy_timeout(5000)&_pragma=foreign_keys(ON)&_pragma=synchronous(NORMAL)"
	}

	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// SQLite works most reliably under a single serialized writer pool.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}

	s := &Store{db: db, cipher: cipher}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate schema: %w", err)
	}
	return s, nil
}

func (s *Store) Close() error {
	if s.db == nil {
		return nil
	}
	return s.db.Close()
}

func (s *Store) migrate() error {
	schema := `
CREATE TABLE IF NOT EXISTS users (
	id            INTEGER PRIMARY KEY AUTOINCREMENT,
	username      TEXT NOT NULL UNIQUE,
	email         TEXT NOT NULL DEFAULT '',
	qq_target     TEXT NOT NULL DEFAULT '',
	webhook_url   TEXT NOT NULL DEFAULT '',
	password_hash TEXT NOT NULL,
	created_at    TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS component_configs (
	id              INTEGER PRIMARY KEY AUTOINCREMENT,
	user_id         INTEGER NOT NULL,
	server_ip       TEXT NOT NULL,
	username        TEXT NOT NULL DEFAULT '',
	password_enc    TEXT NOT NULL DEFAULT '',
	private_key_enc TEXT NOT NULL DEFAULT '',
	use_sudo        INTEGER NOT NULL DEFAULT 0,
	component       TEXT NOT NULL,
	config_key      TEXT NOT NULL,
	config_value    TEXT NOT NULL DEFAULT '',
	is_verified     INTEGER NOT NULL DEFAULT 0,
	is_enabled      INTEGER NOT NULL DEFAULT 1,
	last_log_hash   TEXT NOT NULL DEFAULT '',
	updated_at      TEXT NOT NULL,
	FOREIGN KEY(user_id) REFERENCES users(id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_configs_user_key ON component_configs(user_id, config_key);
CREATE INDEX IF NOT EXISTS idx_configs_server ON component_configs(server_ip, config_key);

CREATE TABLE IF NOT EXISTS informations (
	id                INTEGER PRIMARY KEY AUTOINCREMENT,
	user_id           INTEGER NOT NULL,
	server_ip         TEXT NOT NULL DEFAULT '',
	component         TEXT NOT NULL DEFAULT '',
	error_summary     TEXT NOT NULL DEFAULT '',
	analysis_result   TEXT NOT NULL DEFAULT '',
	suggested_actions TEXT NOT NULL DEFAULT '[]',
	raw_log           TEXT NOT NULL DEFAULT '',
	risk_level        TEXT NOT NULL DEFAULT '无',
	created_at        TEXT NOT NULL,
	FOREIGN KEY(user_id) REFERENCES users(id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_info_user_created ON informations(user_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_info_server_created ON informations(user_id, server_ip, created_at DESC);

CREATE TABLE IF NOT EXISTS user_processes (
	id             INTEGER PRIMARY KEY AUTOINCREMENT,
	user_id        INTEGER NOT NULL,
	server_ip      TEXT NOT NULL DEFAULT '',
	component      TEXT NOT NULL DEFAULT '',
	problem_log    TEXT NOT NULL DEFAULT '',
	process_method TEXT NOT NULL DEFAULT '',
	process_time   TEXT NOT NULL,
	FOREIGN KEY(user_id) REFERENCES users(id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_process_user_time ON user_processes(user_id, process_time DESC);
`
	if _, err := s.db.Exec(schema); err != nil {
		return err
	}
	if err := s.migrateSessions(); err != nil {
		return err
	}
	if err := s.migrateAliases(); err != nil {
		return err
	}
	return s.migrateAIProviders()
}

func formatTime(t time.Time) string {
	if t.IsZero() {
		t = time.Now()
	}
	return t.Local().Format(timeLayout)
}

func parseTime(raw string) time.Time {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}
	}
	for _, layout := range []string{timeLayout, time.RFC3339, "2006-01-02 15:04:05"} {
		if t, err := time.ParseInLocation(layout, raw, time.Local); err == nil {
			return t
		}
	}
	return time.Time{}
}

func (s *Store) encrypt(plain string) (string, error) {
	if s.cipher == nil || plain == "" {
		return plain, nil
	}
	return s.cipher.Encrypt(plain)
}

func (s *Store) decrypt(enc string) string {
	if s.cipher == nil || enc == "" {
		return enc
	}
	plain, err := s.cipher.Decrypt(enc)
	if err != nil {
		return ""
	}
	return plain
}
