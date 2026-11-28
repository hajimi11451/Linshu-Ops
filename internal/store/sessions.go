package store

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

const (
	RuntimeNative   = "native"
	RuntimeOpenCode = "opencode"

	ApprovalManual = "manual"
	ApprovalAuto   = "auto"

	ApprovalStatusPending  = "PENDING"
	ApprovalStatusApproved = "APPROVED"
	ApprovalStatusRejected = "REJECTED"
	ApprovalStatusExpired  = "EXPIRED"
)

// ServerSession binds one isolated conversation thread strictly to (UserID, ServerIP, WorkspaceDir).
type ServerSession struct {
	ID                int64     `json:"id"`
	UserID            int64     `json:"userId"`
	ServerIP          string    `json:"serverIp"`
	Title             string    `json:"title"`
	WorkspaceDir      string    `json:"workspaceDir"`
	RuntimeMode       string    `json:"runtimeMode"`
	ApprovalMode      string    `json:"approvalMode"`
	OpenCodeSessionID string    `json:"openCodeSessionId,omitempty"`
	CreatedAt         time.Time `json:"createdAt"`
	UpdatedAt         time.Time `json:"updatedAt"`
}

// SessionMessage stores chat transcript entries per isolated ServerSession.
type SessionMessage struct {
	ID        int64     `json:"id"`
	SessionID int64     `json:"sessionId"`
	Role      string    `json:"role"`
	MsgType   string    `json:"type"`
	Content   string    `json:"content"`
	MetaJSON  string    `json:"metaJson,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
}

// Approval represents a one-time, single-server command approval ticket.
type Approval struct {
	ID        string    `json:"id"`
	SessionID int64     `json:"sessionId"`
	UserID    int64     `json:"userId"`
	ServerIP  string    `json:"serverIp"`
	Command   string    `json:"command"`
	UseSudo   bool      `json:"useSudo"`
	RiskLevel string    `json:"riskLevel"`
	Reason    string    `json:"reason"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"createdAt"`
	ExpiresAt time.Time `json:"expiresAt"`
}

func NormalizeRuntimeMode(v string) string {
	if strings.EqualFold(strings.TrimSpace(v), RuntimeOpenCode) {
		return RuntimeOpenCode
	}
	return RuntimeNative
}

func NormalizeApprovalMode(v string) string {
	if strings.EqualFold(strings.TrimSpace(v), ApprovalAuto) {
		return ApprovalAuto
	}
	return ApprovalManual
}

func (s *Store) migrateSessions() error {
	schema := `
CREATE TABLE IF NOT EXISTS server_sessions (
	id                  INTEGER PRIMARY KEY AUTOINCREMENT,
	user_id             INTEGER NOT NULL,
	server_ip           TEXT NOT NULL,
	title               TEXT NOT NULL DEFAULT '',
	workspace_dir       TEXT NOT NULL,
	runtime_mode        TEXT NOT NULL DEFAULT 'native',
	approval_mode       TEXT NOT NULL DEFAULT 'manual',
	opencode_session_id TEXT NOT NULL DEFAULT '',
	created_at          TEXT NOT NULL,
	updated_at          TEXT NOT NULL,
	FOREIGN KEY(user_id) REFERENCES users(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_srv_sessions_user_ip ON server_sessions(user_id, server_ip, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_srv_sessions_oc ON server_sessions(opencode_session_id);

CREATE TABLE IF NOT EXISTS session_messages (
	id         INTEGER PRIMARY KEY AUTOINCREMENT,
	session_id INTEGER NOT NULL,
	role       TEXT NOT NULL,
	msg_type   TEXT NOT NULL DEFAULT 'text',
	content    TEXT NOT NULL DEFAULT '',
	meta_json  TEXT NOT NULL DEFAULT '{}',
	created_at TEXT NOT NULL,
	FOREIGN KEY(session_id) REFERENCES server_sessions(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_session_msgs_sid ON session_messages(session_id, id ASC);

CREATE TABLE IF NOT EXISTS approvals (
	id          TEXT PRIMARY KEY,
	session_id  INTEGER NOT NULL,
	user_id     INTEGER NOT NULL,
	server_ip   TEXT NOT NULL,
	command     TEXT NOT NULL,
	use_sudo    INTEGER NOT NULL DEFAULT 0,
	risk_level  TEXT NOT NULL DEFAULT '中',
	reason      TEXT NOT NULL DEFAULT '',
	status      TEXT NOT NULL DEFAULT 'PENDING',
	created_at  TEXT NOT NULL,
	expires_at  TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_approvals_session ON approvals(session_id, status);
`
	_, err := s.db.Exec(schema)
	return err
}

func (s *Store) CreateServerSession(sess *ServerSession) error {
	now := formatTime(time.Now())
	sess.RuntimeMode = NormalizeRuntimeMode(sess.RuntimeMode)
	sess.ApprovalMode = NormalizeApprovalMode(sess.ApprovalMode)
	if strings.TrimSpace(sess.Title) == "" {
		sess.Title = "运维会话 " + time.Now().Format("01-02 15:04")
	}
	res, err := s.db.Exec(
		`INSERT INTO server_sessions
		 (user_id, server_ip, title, workspace_dir, runtime_mode, approval_mode, opencode_session_id, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		sess.UserID, strings.TrimSpace(sess.ServerIP), strings.TrimSpace(sess.Title),
		sess.WorkspaceDir, sess.RuntimeMode, sess.ApprovalMode, sess.OpenCodeSessionID, now, now,
	)
	if err != nil {
		return err
	}
	id, _ := res.LastInsertId()
	sess.ID = id
	sess.CreatedAt = parseTime(now)
	sess.UpdatedAt = sess.CreatedAt
	return nil
}

func (s *Store) ListServerSessions(userID int64, serverIP string) ([]*ServerSession, error) {
	rows, err := s.db.Query(
		`SELECT id, user_id, server_ip, title, workspace_dir, runtime_mode, approval_mode, opencode_session_id, created_at, updated_at
		 FROM server_sessions
		 WHERE user_id = ? AND server_ip = ?
		 ORDER BY updated_at DESC, id DESC LIMIT 50`,
		userID, strings.TrimSpace(serverIP),
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*ServerSession
	for rows.Next() {
		var item ServerSession
		var created, updated string
		if err := rows.Scan(
			&item.ID, &item.UserID, &item.ServerIP, &item.Title, &item.WorkspaceDir,
			&item.RuntimeMode, &item.ApprovalMode, &item.OpenCodeSessionID, &created, &updated,
		); err != nil {
			return nil, err
		}
		item.CreatedAt = parseTime(created)
		item.UpdatedAt = parseTime(updated)
		out = append(out, &item)
	}
	return out, rows.Err()
}

func (s *Store) GetServerSession(id, userID int64) (*ServerSession, error) {
	row := s.db.QueryRow(
		`SELECT id, user_id, server_ip, title, workspace_dir, runtime_mode, approval_mode, opencode_session_id, created_at, updated_at
		 FROM server_sessions WHERE id = ? AND user_id = ?`,
		id, userID,
	)
	return scanServerSession(row)
}

func (s *Store) GetServerSessionByOpenCodeID(ocSessionID string) (*ServerSession, error) {
	ocSessionID = strings.TrimSpace(ocSessionID)
	if ocSessionID == "" {
		return nil, ErrNotFound
	}
	row := s.db.QueryRow(
		`SELECT id, user_id, server_ip, title, workspace_dir, runtime_mode, approval_mode, opencode_session_id, created_at, updated_at
		 FROM server_sessions WHERE opencode_session_id = ? ORDER BY updated_at DESC LIMIT 1`,
		ocSessionID,
	)
	return scanServerSession(row)
}

func scanServerSession(row *sql.Row) (*ServerSession, error) {
	var item ServerSession
	var created, updated string
	if err := row.Scan(
		&item.ID, &item.UserID, &item.ServerIP, &item.Title, &item.WorkspaceDir,
		&item.RuntimeMode, &item.ApprovalMode, &item.OpenCodeSessionID, &created, &updated,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	item.CreatedAt = parseTime(created)
	item.UpdatedAt = parseTime(updated)
	return &item, nil
}

func (s *Store) UpdateServerSessionOpenCodeID(id int64, ocSessionID string) error {
	_, err := s.db.Exec(
		`UPDATE server_sessions SET opencode_session_id = ?, updated_at = ? WHERE id = ?`,
		strings.TrimSpace(ocSessionID), formatTime(time.Now()), id,
	)
	return err
}

func (s *Store) UpdateServerSessionSettings(id, userID int64, runtimeMode, approvalMode, title string) error {
	now := formatTime(time.Now())
	if strings.TrimSpace(title) != "" {
		_, err := s.db.Exec(
			`UPDATE server_sessions SET runtime_mode = ?, approval_mode = ?, title = ?, updated_at = ? WHERE id = ? AND user_id = ?`,
			NormalizeRuntimeMode(runtimeMode), NormalizeApprovalMode(approvalMode), strings.TrimSpace(title), now, id, userID,
		)
		return err
	}
	_, err := s.db.Exec(
		`UPDATE server_sessions SET runtime_mode = ?, approval_mode = ?, updated_at = ? WHERE id = ? AND user_id = ?`,
		NormalizeRuntimeMode(runtimeMode), NormalizeApprovalMode(approvalMode), now, id, userID,
	)
	return err
}

func (s *Store) TouchServerSession(id int64) {
	_, _ = s.db.Exec(`UPDATE server_sessions SET updated_at = ? WHERE id = ?`, formatTime(time.Now()), id)
}

func (s *Store) DeleteServerSession(id, userID int64) (int64, error) {
	res, err := s.db.Exec(`DELETE FROM server_sessions WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (s *Store) AppendSessionMessage(msg *SessionMessage) error {
	now := formatTime(time.Now())
	if msg.MsgType == "" {
		msg.MsgType = "text"
	}
	if msg.MetaJSON == "" {
		msg.MetaJSON = "{}"
	}
	res, err := s.db.Exec(
		`INSERT INTO session_messages (session_id, role, msg_type, content, meta_json, created_at)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		msg.SessionID, msg.Role, msg.MsgType, msg.Content, msg.MetaJSON, now,
	)
	if err != nil {
		return err
	}
	id, _ := res.LastInsertId()
	msg.ID = id
	msg.CreatedAt = parseTime(now)
	s.TouchServerSession(msg.SessionID)
	return nil
}

func (s *Store) ListSessionMessages(sessionID int64, limit int) ([]*SessionMessage, error) {
	if limit <= 0 || limit > 300 {
		limit = 200
	}
	rows, err := s.db.Query(
		`SELECT id, session_id, role, msg_type, content, meta_json, created_at
		 FROM session_messages WHERE session_id = ?
		 ORDER BY id ASC LIMIT ?`,
		sessionID, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*SessionMessage
	for rows.Next() {
		var m SessionMessage
		var ts string
		if err := rows.Scan(&m.ID, &m.SessionID, &m.Role, &m.MsgType, &m.Content, &m.MetaJSON, &ts); err != nil {
			return nil, err
		}
		m.CreatedAt = parseTime(ts)
		out = append(out, &m)
	}
	return out, rows.Err()
}

// ---- One-Time Approvals ----

func (s *Store) CreateApproval(a *Approval) error {
	now := time.Now()
	if a.ExpiresAt.IsZero() {
		a.ExpiresAt = now.Add(15 * time.Minute)
	}
	if a.Status == "" {
		a.Status = ApprovalStatusPending
	}
	useSudo := 0
	if a.UseSudo {
		useSudo = 1
	}
	_, err := s.db.Exec(
		`INSERT INTO approvals (id, session_id, user_id, server_ip, command, use_sudo, risk_level, reason, status, created_at, expires_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		a.ID, a.SessionID, a.UserID, strings.TrimSpace(a.ServerIP), a.Command, useSudo,
		a.RiskLevel, a.Reason, a.Status, formatTime(now), formatTime(a.ExpiresAt),
	)
	if err != nil {
		return err
	}
	a.CreatedAt = now
	return nil
}

// ConsumeApproval atomically validates ownership, expiry, and PENDING state, marking it APPROVED once.
func (s *Store) ConsumeApproval(id string, userID int64, serverIP string) (*Approval, error) {
	row := s.db.QueryRow(
		`SELECT id, session_id, user_id, server_ip, command, use_sudo, risk_level, reason, status, created_at, expires_at
		 FROM approvals WHERE id = ? AND user_id = ?`,
		strings.TrimSpace(id), userID,
	)
	var a Approval
	var useSudo int
	var created, expires string
	if err := row.Scan(
		&a.ID, &a.SessionID, &a.UserID, &a.ServerIP, &a.Command, &useSudo,
		&a.RiskLevel, &a.Reason, &a.Status, &created, &expires,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	a.UseSudo = useSudo != 0
	a.CreatedAt = parseTime(created)
	a.ExpiresAt = parseTime(expires)

	if serverIP != "" && a.ServerIP != strings.TrimSpace(serverIP) {
		return nil, errors.New("审批票据与当前目标服务器不匹配")
	}
	if a.Status != ApprovalStatusPending {
		return nil, errors.New("该审批票据已被使用或失效")
	}
	if time.Now().After(a.ExpiresAt) {
		_, _ = s.db.Exec(`UPDATE approvals SET status = ? WHERE id = ?`, ApprovalStatusExpired, a.ID)
		return nil, errors.New("该审批票据已过期，请重新发起任务")
	}

	res, err := s.db.Exec(
		`UPDATE approvals SET status = ? WHERE id = ? AND status = ?`,
		ApprovalStatusApproved, a.ID, ApprovalStatusPending,
	)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, errors.New("该审批票据已被并发消耗")
	}
	a.Status = ApprovalStatusApproved
	return &a, nil
}
