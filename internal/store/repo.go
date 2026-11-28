package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

var ErrNotFound = errors.New("record not found")

// ---- Users ----

func (s *Store) CreateUser(u *User) error {
	now := formatTime(time.Now())
	res, err := s.db.Exec(
		`INSERT INTO users (username, email, qq_target, webhook_url, password_hash, created_at)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		strings.TrimSpace(u.Username),
		strings.TrimSpace(u.Email),
		strings.TrimSpace(u.QQTarget),
		strings.TrimSpace(u.WebhookURL),
		u.PasswordHash,
		now,
	)
	if err != nil {
		return err
	}
	id, _ := res.LastInsertId()
	u.ID = id
	u.CreatedAt = parseTime(now)
	return nil
}

func (s *Store) GetUserByUsername(username string) (*User, error) {
	row := s.db.QueryRow(
		`SELECT id, username, email, qq_target, webhook_url, password_hash, created_at
		 FROM users WHERE username = ?`,
		strings.TrimSpace(username),
	)
	return scanUser(row)
}

func (s *Store) GetUserByID(id int64) (*User, error) {
	row := s.db.QueryRow(
		`SELECT id, username, email, qq_target, webhook_url, password_hash, created_at
		 FROM users WHERE id = ?`,
		id,
	)
	return scanUser(row)
}

func (s *Store) ListUsers() ([]*User, error) {
	rows, err := s.db.Query(
		`SELECT id, username, email, qq_target, webhook_url, password_hash, created_at FROM users ORDER BY id ASC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*User
	for rows.Next() {
		var u User
		var created string
		if err := rows.Scan(&u.ID, &u.Username, &u.Email, &u.QQTarget, &u.WebhookURL, &u.PasswordHash, &created); err != nil {
			return nil, err
		}
		u.CreatedAt = parseTime(created)
		out = append(out, &u)
	}
	return out, rows.Err()
}

func (s *Store) UpdateUserAlertChannels(userID int64, email, qqTarget, webhookURL string) error {
	_, err := s.db.Exec(
		`UPDATE users SET email = ?, qq_target = ?, webhook_url = ? WHERE id = ?`,
		strings.TrimSpace(email),
		strings.TrimSpace(qqTarget),
		strings.TrimSpace(webhookURL),
		userID,
	)
	return err
}

func scanUser(row *sql.Row) (*User, error) {
	var u User
	var created string
	if err := row.Scan(&u.ID, &u.Username, &u.Email, &u.QQTarget, &u.WebhookURL, &u.PasswordHash, &created); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	u.CreatedAt = parseTime(created)
	return &u, nil
}

// ---- ComponentConfig ----

func (s *Store) UpsertConfig(cfg *ComponentConfig) error {
	pwEnc, err := s.encrypt(cfg.Password)
	if err != nil {
		return err
	}
	keyEnc, err := s.encrypt(cfg.PrivateKey)
	if err != nil {
		return err
	}
	now := formatTime(time.Now())
	useSudo := 0
	if cfg.UseSudo {
		useSudo = 1
	}

	// Check existing match by (user_id, server_ip, component, config_key)
	var existingID int64
	err = s.db.QueryRow(
		`SELECT id FROM component_configs
		 WHERE user_id = ? AND server_ip = ? AND component = ? AND config_key = ?
		 ORDER BY id DESC LIMIT 1`,
		cfg.UserID, strings.TrimSpace(cfg.ServerIP), strings.TrimSpace(cfg.Component), strings.TrimSpace(cfg.ConfigKey),
	).Scan(&existingID)

	if err == nil && existingID > 0 {
		_, err = s.db.Exec(
			`UPDATE component_configs
			 SET username = ?, password_enc = ?, private_key_enc = ?, use_sudo = ?,
			     config_value = ?, is_verified = ?, is_enabled = ?, updated_at = ?
			 WHERE id = ?`,
			strings.TrimSpace(cfg.Username), pwEnc, keyEnc, useSudo,
			cfg.ConfigValue, cfg.IsVerified, cfg.IsEnabled, now, existingID,
		)
		if err != nil {
			return err
		}
		cfg.ID = existingID
		cfg.UpdatedAt = parseTime(now)
		return nil
	}

	res, err := s.db.Exec(
		`INSERT INTO component_configs
		 (user_id, server_ip, username, password_enc, private_key_enc, use_sudo, component, config_key, config_value, is_verified, is_enabled, last_log_hash, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		cfg.UserID,
		strings.TrimSpace(cfg.ServerIP),
		strings.TrimSpace(cfg.Username),
		pwEnc,
		keyEnc,
		useSudo,
		strings.TrimSpace(cfg.Component),
		strings.TrimSpace(cfg.ConfigKey),
		cfg.ConfigValue,
		cfg.IsVerified,
		cfg.IsEnabled,
		cfg.LastLogHash,
		now,
	)
	if err != nil {
		return err
	}
	id, _ := res.LastInsertId()
	cfg.ID = id
	cfg.UpdatedAt = parseTime(now)
	return nil
}

func (s *Store) ListConfigsByUser(userID int64) ([]*ComponentConfig, error) {
	return s.queryConfigs(
		`SELECT id, user_id, server_ip, username, password_enc, private_key_enc, use_sudo,
		        component, config_key, config_value, is_verified, is_enabled, last_log_hash, updated_at
		 FROM component_configs WHERE user_id = ? ORDER BY updated_at DESC, id DESC`,
		userID,
	)
}

func (s *Store) ListEnabledConfigsByKey(configKey string) ([]*ComponentConfig, error) {
	return s.queryConfigs(
		`SELECT id, user_id, server_ip, username, password_enc, private_key_enc, use_sudo,
		        component, config_key, config_value, is_verified, is_enabled, last_log_hash, updated_at
		 FROM component_configs WHERE config_key = ? AND is_enabled = 1 ORDER BY updated_at DESC, id DESC`,
		configKey,
	)
}

func (s *Store) ListUserConfigsByKey(userID int64, configKey string) ([]*ComponentConfig, error) {
	return s.queryConfigs(
		`SELECT id, user_id, server_ip, username, password_enc, private_key_enc, use_sudo,
		        component, config_key, config_value, is_verified, is_enabled, last_log_hash, updated_at
		 FROM component_configs WHERE user_id = ? AND config_key = ? ORDER BY updated_at DESC, id DESC`,
		userID, configKey,
	)
}

func (s *Store) GetConfigByID(id, userID int64) (*ComponentConfig, error) {
	list, err := s.queryConfigs(
		`SELECT id, user_id, server_ip, username, password_enc, private_key_enc, use_sudo,
		        component, config_key, config_value, is_verified, is_enabled, last_log_hash, updated_at
		 FROM component_configs WHERE id = ? AND user_id = ?`,
		id, userID,
	)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, ErrNotFound
	}
	return list[0], nil
}

func (s *Store) FindServerCredentials(userID int64, serverIP string) (*ComponentConfig, error) {
	list, err := s.queryConfigs(
		`SELECT id, user_id, server_ip, username, password_enc, private_key_enc, use_sudo,
		        component, config_key, config_value, is_verified, is_enabled, last_log_hash, updated_at
		 FROM component_configs
		 WHERE user_id = ? AND server_ip = ?
		 ORDER BY CASE WHEN config_key = 'system_monitor' THEN 0 ELSE 1 END, updated_at DESC
		 LIMIT 1`,
		userID, strings.TrimSpace(serverIP),
	)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, ErrNotFound
	}
	return list[0], nil
}

func (s *Store) DeleteConfig(id, userID int64) (int64, error) {
	res, err := s.db.Exec(`DELETE FROM component_configs WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (s *Store) UpdateConfigEnabled(id, userID int64, enabled int) (int64, error) {
	res, err := s.db.Exec(
		`UPDATE component_configs SET is_enabled = ?, updated_at = ? WHERE id = ? AND user_id = ?`,
		enabled, formatTime(time.Now()), id, userID,
	)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (s *Store) SetServerMonitorEnabled(userID int64, serverIP string, enabled int) (int64, error) {
	res, err := s.db.Exec(
		`UPDATE component_configs SET is_enabled = ?, updated_at = ?
		 WHERE user_id = ? AND server_ip = ? AND config_key = ?`,
		enabled, formatTime(time.Now()), userID, strings.TrimSpace(serverIP), ConfigKeySystemMonitor,
	)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (s *Store) UpdateConfigLogHash(id int64, hash string) error {
	_, err := s.db.Exec(`UPDATE component_configs SET last_log_hash = ? WHERE id = ?`, hash, id)
	return err
}

func (s *Store) queryConfigs(query string, args ...any) ([]*ComponentConfig, error) {
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []*ComponentConfig
	for rows.Next() {
		var c ComponentConfig
		var pwEnc, keyEnc, updated string
		var useSudo int
		if err := rows.Scan(
			&c.ID, &c.UserID, &c.ServerIP, &c.Username, &pwEnc, &keyEnc, &useSudo,
			&c.Component, &c.ConfigKey, &c.ConfigValue, &c.IsVerified, &c.IsEnabled,
			&c.LastLogHash, &updated,
		); err != nil {
			return nil, err
		}
		c.Password = s.decrypt(pwEnc)
		c.PrivateKey = s.decrypt(keyEnc)
		c.UseSudo = useSudo != 0
		c.UpdatedAt = parseTime(updated)
		out = append(out, &c)
	}
	return out, rows.Err()
}

// ---- Information (Inspection Alerts) ----

func (s *Store) InsertInfo(info *Information) error {
	now := formatTime(info.CreatedAt)
	res, err := s.db.Exec(
		`INSERT INTO informations
		 (user_id, server_ip, component, error_summary, analysis_result, suggested_actions, raw_log, risk_level, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		info.UserID,
		strings.TrimSpace(info.ServerIP),
		strings.TrimSpace(info.Component),
		info.ErrorSummary,
		info.AnalysisResult,
		info.SuggestedActions,
		info.RawLog,
		info.RiskLevel,
		now,
	)
	if err != nil {
		return err
	}
	id, _ := res.LastInsertId()
	info.ID = id
	info.CreatedAt = parseTime(now)
	return nil
}

func (s *Store) QueryInfos(f InfoFilter) ([]*Information, error) {
	var where []string
	var args []any

	if f.UserID > 0 {
		where = append(where, "user_id = ?")
		args = append(args, f.UserID)
	}
	if f.ID > 0 {
		where = append(where, "id = ?")
		args = append(args, f.ID)
	}
	if strings.TrimSpace(f.ServerIP) != "" {
		where = append(where, "server_ip LIKE ?")
		args = append(args, "%"+strings.TrimSpace(f.ServerIP)+"%")
	}
	if strings.TrimSpace(f.Component) != "" {
		where = append(where, "LOWER(component) LIKE ?")
		args = append(args, "%"+strings.ToLower(strings.TrimSpace(f.Component))+"%")
	}
	if strings.TrimSpace(f.ErrorSummary) != "" {
		where = append(where, "error_summary LIKE ?")
		args = append(args, "%"+strings.TrimSpace(f.ErrorSummary)+"%")
	}
	if strings.TrimSpace(f.RiskLevel) != "" {
		where = append(where, "risk_level = ?")
		args = append(args, strings.TrimSpace(f.RiskLevel))
	}
	if f.StartTime != nil {
		where = append(where, "created_at >= ?")
		args = append(args, formatTime(*f.StartTime))
	}
	if f.EndTime != nil {
		where = append(where, "created_at <= ?")
		args = append(args, formatTime(*f.EndTime))
	}

	q := `SELECT id, user_id, server_ip, component, error_summary, analysis_result,
	             suggested_actions, raw_log, risk_level, created_at
	      FROM informations`
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	q += " ORDER BY created_at DESC, id DESC LIMIT 500"

	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []*Information
	for rows.Next() {
		var item Information
		var created string
		if err := rows.Scan(
			&item.ID, &item.UserID, &item.ServerIP, &item.Component, &item.ErrorSummary,
			&item.AnalysisResult, &item.SuggestedActions, &item.RawLog, &item.RiskLevel, &created,
		); err != nil {
			return nil, err
		}
		item.CreatedAt = parseTime(created)
		out = append(out, &item)
	}
	return out, rows.Err()
}

func (s *Store) ListRecentInfos(userID int64, serverIP string, since time.Time) ([]*Information, error) {
	rows, err := s.db.Query(
		`SELECT id, user_id, server_ip, component, error_summary, analysis_result,
		        suggested_actions, raw_log, risk_level, created_at
		 FROM informations
		 WHERE user_id = ? AND server_ip = ? AND created_at >= ?
		 ORDER BY created_at DESC, id DESC`,
		userID, strings.TrimSpace(serverIP), formatTime(since),
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Information
	for rows.Next() {
		var item Information
		var created string
		if err := rows.Scan(
			&item.ID, &item.UserID, &item.ServerIP, &item.Component, &item.ErrorSummary,
			&item.AnalysisResult, &item.SuggestedActions, &item.RawLog, &item.RiskLevel, &created,
		); err != nil {
			return nil, err
		}
		item.CreatedAt = parseTime(created)
		out = append(out, &item)
	}
	return out, rows.Err()
}

func (s *Store) ListRecentHighRiskInfos(since time.Time) ([]*Information, error) {
	rows, err := s.db.Query(
		`SELECT id, user_id, server_ip, component, error_summary, analysis_result,
		        suggested_actions, raw_log, risk_level, created_at
		 FROM informations
		 WHERE risk_level = '高' AND created_at >= ?
		 ORDER BY created_at DESC`,
		formatTime(since),
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Information
	for rows.Next() {
		var item Information
		var created string
		if err := rows.Scan(
			&item.ID, &item.UserID, &item.ServerIP, &item.Component, &item.ErrorSummary,
			&item.AnalysisResult, &item.SuggestedActions, &item.RawLog, &item.RiskLevel, &created,
		); err != nil {
			return nil, err
		}
		item.CreatedAt = parseTime(created)
		out = append(out, &item)
	}
	return out, rows.Err()
}

func (s *Store) DeleteInfo(id, userID int64) (int64, error) {
	res, err := s.db.Exec(`DELETE FROM informations WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (s *Store) DeleteAllInfo(userID int64) (int64, error) {
	res, err := s.db.Exec(`DELETE FROM informations WHERE user_id = ?`, userID)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (s *Store) DeleteInfoByServerIP(userID int64, serverIP string) (int64, error) {
	res, err := s.db.Exec(`DELETE FROM informations WHERE user_id = ? AND server_ip = ?`, userID, strings.TrimSpace(serverIP))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (s *Store) PruneOldInfos(before time.Time) (int64, error) {
	res, err := s.db.Exec(`DELETE FROM informations WHERE created_at < ?`, formatTime(before))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// ---- UserProcess ----

func (s *Store) InsertProcess(p *UserProcess) error {
	now := formatTime(p.ProcessTime)
	res, err := s.db.Exec(
		`INSERT INTO user_processes (user_id, server_ip, component, problem_log, process_method, process_time)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		p.UserID,
		strings.TrimSpace(p.ServerIP),
		strings.TrimSpace(p.Component),
		p.ProblemLog,
		p.ProcessMethod,
		now,
	)
	if err != nil {
		return err
	}
	id, _ := res.LastInsertId()
	p.ID = id
	p.ProcessTime = parseTime(now)
	return nil
}

func (s *Store) QueryProcesses(f ProcessFilter) ([]*UserProcess, error) {
	var where []string
	var args []any

	if f.UserID > 0 {
		where = append(where, "user_id = ?")
		args = append(args, f.UserID)
	}
	if strings.TrimSpace(f.ServerIP) != "" {
		where = append(where, "server_ip LIKE ?")
		args = append(args, "%"+strings.TrimSpace(f.ServerIP)+"%")
	}
	if strings.TrimSpace(f.Component) != "" {
		where = append(where, "LOWER(component) LIKE ?")
		args = append(args, "%"+strings.ToLower(strings.TrimSpace(f.Component))+"%")
	}
	if strings.TrimSpace(f.ProcessMethod) != "" {
		where = append(where, "process_method LIKE ?")
		args = append(args, "%"+strings.TrimSpace(f.ProcessMethod)+"%")
	}
	if f.StartTime != nil {
		where = append(where, "process_time >= ?")
		args = append(args, formatTime(*f.StartTime))
	}
	if f.EndTime != nil {
		where = append(where, "process_time <= ?")
		args = append(args, formatTime(*f.EndTime))
	}

	q := `SELECT id, user_id, server_ip, component, problem_log, process_method, process_time FROM user_processes`
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	q += " ORDER BY process_time DESC, id DESC LIMIT 500"

	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, fmt.Errorf("query user_processes: %w", err)
	}
	defer rows.Close()

	var out []*UserProcess
	for rows.Next() {
		var p UserProcess
		var ts string
		if err := rows.Scan(&p.ID, &p.UserID, &p.ServerIP, &p.Component, &p.ProblemLog, &p.ProcessMethod, &ts); err != nil {
			return nil, err
		}
		p.ProcessTime = parseTime(ts)
		out = append(out, &p)
	}
	return out, rows.Err()
}
