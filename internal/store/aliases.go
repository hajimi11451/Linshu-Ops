package store

import (
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode/utf8"
)

func (s *Store) migrateAliases() error {
	schema := `
CREATE TABLE IF NOT EXISTS server_aliases (
	user_id    INTEGER NOT NULL,
	server_ip  TEXT NOT NULL,
	alias      TEXT NOT NULL DEFAULT '',
	updated_at TEXT NOT NULL,
	PRIMARY KEY(user_id, server_ip),
	FOREIGN KEY(user_id) REFERENCES users(id) ON DELETE CASCADE
);
`
	_, err := s.db.Exec(schema)
	return err
}

// SetServerAlias creates, updates, or clears (when alias is empty) a user's friendly server alias.
func (s *Store) SetServerAlias(userID int64, serverIP, alias string) error {
	ip := strings.TrimSpace(serverIP)
	if ip == "" {
		return errors.New("serverIp 不能为空")
	}
	clean := strings.TrimSpace(alias)
	if utf8.RuneCountInString(clean) > 64 {
		runes := []rune(clean)
		clean = string(runes[:64])
	}
	if clean == "" {
		_, err := s.db.Exec(`DELETE FROM server_aliases WHERE user_id = ? AND server_ip = ?`, userID, ip)
		return err
	}
	_, err := s.db.Exec(
		`INSERT INTO server_aliases (user_id, server_ip, alias, updated_at)
		 VALUES (?, ?, ?, ?)
		 ON CONFLICT(user_id, server_ip) DO UPDATE SET alias = excluded.alias, updated_at = excluded.updated_at`,
		userID, ip, clean, formatTime(time.Now()),
	)
	return err
}

// GetServerAlias returns the alias for (userID, serverIP), or "" if unset.
func (s *Store) GetServerAlias(userID int64, serverIP string) string {
	ip := strings.TrimSpace(serverIP)
	if ip == "" {
		return ""
	}
	var alias string
	err := s.db.QueryRow(
		`SELECT alias FROM server_aliases WHERE user_id = ? AND server_ip = ?`,
		userID, ip,
	).Scan(&alias)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			return ""
		}
		return ""
	}
	return strings.TrimSpace(alias)
}

// ListServerAliases returns a map of serverIP -> alias for a user.
func (s *Store) ListServerAliases(userID int64) (map[string]string, error) {
	rows, err := s.db.Query(
		`SELECT server_ip, alias FROM server_aliases WHERE user_id = ?`,
		userID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make(map[string]string)
	for rows.Next() {
		var ip, alias string
		if err := rows.Scan(&ip, &alias); err != nil {
			return nil, err
		}
		alias = strings.TrimSpace(alias)
		if ip != "" && alias != "" {
			out[ip] = alias
		}
	}
	return out, rows.Err()
}

// FindServerIPByAlias resolves a server alias (case-insensitive exact match, then unique substring match)
// back to its canonical server_ip. Returns "" if not matched.
func (s *Store) FindServerIPByAlias(userID int64, query string) string {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return ""
	}
	aliases, err := s.ListServerAliases(userID)
	if err != nil || len(aliases) == 0 {
		return ""
	}
	for ip, alias := range aliases {
		if strings.ToLower(alias) == q {
			return ip
		}
	}
	var matchedIP string
	matchCount := 0
	for ip, alias := range aliases {
		if strings.Contains(strings.ToLower(alias), q) {
			matchedIP = ip
			matchCount++
		}
	}
	if matchCount == 1 {
		return matchedIP
	}
	return ""
}

// FormatServerLabel formats "Alias (IP)" if alias exists, otherwise "IP".
func FormatServerLabel(serverIP, alias string) string {
	ip := strings.TrimSpace(serverIP)
	a := strings.TrimSpace(alias)
	if a == "" {
		return ip
	}
	if ip == "" {
		return a
	}
	return a + " (" + ip + ")"
}
