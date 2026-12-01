package store

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

// NormalizeAPIType normalizes provider wire protocol ("openai" | "anthropic" | "gemini").
func NormalizeAPIType(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "anthropic", "claude":
		return "anthropic"
	case "gemini", "google":
		return "gemini"
	default:
		return "openai"
	}
}

// AIProvider stores one AI endpoint configuration (with AES-256-GCM encrypted API key).
type AIProvider struct {
	ID                int64     `json:"id"`
	Name              string    `json:"name"`
	APIType           string    `json:"apiType"` // "openai" | "anthropic" | "gemini"
	BaseURL           string    `json:"baseUrl"`
	APIKey            string    `json:"-"`
	APIKeyMasked      string    `json:"apiKeyMasked"`
	HasAPIKey         bool      `json:"hasApiKey"`
	Model             string    `json:"model"`
	AgentModel        string    `json:"agentModel"`
	IsActive          bool      `json:"isActive"`          // true if active for diagnosis or agent
	IsDiagnosisActive bool      `json:"isDiagnosisActive"` // dedicated log-diagnosis AI binding
	IsAgentActive     bool      `json:"isAgentActive"`     // dedicated ops-assistant / OpenCode AI binding
	UpdatedAt         time.Time `json:"updatedAt"`
}

func (s *Store) migrateAIProviders() error {
	schema := `
CREATE TABLE IF NOT EXISTS ai_providers (
	id                  INTEGER PRIMARY KEY AUTOINCREMENT,
	name                TEXT NOT NULL,
	api_type            TEXT NOT NULL DEFAULT 'openai',
	base_url            TEXT NOT NULL,
	api_key_enc         TEXT NOT NULL DEFAULT '',
	model               TEXT NOT NULL DEFAULT '',
	agent_model         TEXT NOT NULL DEFAULT '',
	is_active           INTEGER NOT NULL DEFAULT 0,
	is_diagnosis_active INTEGER NOT NULL DEFAULT 0,
	is_agent_active     INTEGER NOT NULL DEFAULT 0,
	updated_at          TEXT NOT NULL
);
`
	if _, err := s.db.Exec(schema); err != nil {
		return err
	}
	// Idempotent column upgrades for v2.4.0 databases
	for _, alter := range []string{
		`ALTER TABLE ai_providers ADD COLUMN api_type TEXT NOT NULL DEFAULT 'openai'`,
		`ALTER TABLE ai_providers ADD COLUMN is_diagnosis_active INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE ai_providers ADD COLUMN is_agent_active INTEGER NOT NULL DEFAULT 0`,
	} {
		_, _ = s.db.Exec(alter)
	}
	// Backfill role flags from legacy is_active if neither role flag is set yet
	_, _ = s.db.Exec(`
UPDATE ai_providers
SET is_diagnosis_active = 1
WHERE is_active = 1
  AND NOT EXISTS (SELECT 1 FROM ai_providers WHERE is_diagnosis_active = 1)`)
	_, _ = s.db.Exec(`
UPDATE ai_providers
SET is_agent_active = 1
WHERE is_active = 1
  AND NOT EXISTS (SELECT 1 FROM ai_providers WHERE is_agent_active = 1)`)
	return nil
}

// MaskSecret masks an API key for safe display (e.g. "sk-cb9d****c0dd").
func MaskSecret(secret string) string {
	s := strings.TrimSpace(secret)
	if s == "" {
		return ""
	}
	r := []rune(s)
	if len(r) <= 8 {
		return strings.Repeat("*", len(r))
	}
	return string(r[:6]) + "****" + string(r[len(r)-4:])
}

func (s *Store) hydrateProvider(p *AIProvider, apiType, keyEnc, updated string, active, diagActive, agentActive int) {
	p.APIType = NormalizeAPIType(apiType)
	p.APIKey = s.decrypt(keyEnc)
	p.HasAPIKey = strings.TrimSpace(p.APIKey) != ""
	p.APIKeyMasked = MaskSecret(p.APIKey)
	p.IsDiagnosisActive = diagActive != 0
	p.IsAgentActive = agentActive != 0
	p.IsActive = active != 0 || p.IsDiagnosisActive || p.IsAgentActive
	p.UpdatedAt = parseTime(updated)
}

// EnsureDefaultAIProvider seeds the initial active provider from .env if the table is empty.
func (s *Store) EnsureDefaultAIProvider(baseURL, apiKey, model, agentModel string) (*AIProvider, *AIProvider, error) {
	list, err := s.ListAIProviders()
	if err != nil {
		return nil, nil, err
	}
	if len(list) == 0 && (strings.TrimSpace(baseURL) != "" || strings.TrimSpace(apiKey) != "") {
		name := "默认 AI 源"
		if strings.Contains(strings.ToLower(baseURL), "deepseek.com") {
			name = "DeepSeek 官方"
		}
		p := &AIProvider{
			Name:       name,
			APIType:    "openai",
			BaseURL:    strings.TrimRight(strings.TrimSpace(baseURL), "/"),
			APIKey:     strings.TrimSpace(apiKey),
			Model:      strings.TrimSpace(model),
			AgentModel: strings.TrimSpace(agentModel),
		}
		if err := s.SaveAIProvider(p, "all"); err != nil {
			return nil, nil, err
		}
		return p, p, nil
	}
	diagP, _ := s.GetActiveAIProviderByRole("diagnosis")
	agentP, _ := s.GetActiveAIProviderByRole("agent")
	return diagP, agentP, nil
}

func (s *Store) ListAIProviders() ([]*AIProvider, error) {
	rows, err := s.db.Query(
		`SELECT id, name, api_type, base_url, api_key_enc, model, agent_model,
		        is_active, is_diagnosis_active, is_agent_active, updated_at
		 FROM ai_providers
		 ORDER BY is_diagnosis_active DESC, is_agent_active DESC, id ASC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]*AIProvider, 0)
	for rows.Next() {
		var p AIProvider
		var apiType, keyEnc, updated string
		var active, diagActive, agentActive int
		if err := rows.Scan(&p.ID, &p.Name, &apiType, &p.BaseURL, &keyEnc, &p.Model, &p.AgentModel,
			&active, &diagActive, &agentActive, &updated); err != nil {
			return nil, err
		}
		s.hydrateProvider(&p, apiType, keyEnc, updated, active, diagActive, agentActive)
		out = append(out, &p)
	}
	return out, rows.Err()
}

func (s *Store) GetAIProviderByID(id int64) (*AIProvider, error) {
	row := s.db.QueryRow(
		`SELECT id, name, api_type, base_url, api_key_enc, model, agent_model,
		        is_active, is_diagnosis_active, is_agent_active, updated_at
		 FROM ai_providers WHERE id = ?`,
		id,
	)
	var p AIProvider
	var apiType, keyEnc, updated string
	var active, diagActive, agentActive int
	if err := row.Scan(&p.ID, &p.Name, &apiType, &p.BaseURL, &keyEnc, &p.Model, &p.AgentModel,
		&active, &diagActive, &agentActive, &updated); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	s.hydrateProvider(&p, apiType, keyEnc, updated, active, diagActive, agentActive)
	return &p, nil
}

// GetActiveAIProviderByRole returns the provider bound to "diagnosis" or "agent" (falling back to any active/first row).
func (s *Store) GetActiveAIProviderByRole(role string) (*AIProvider, error) {
	col := "is_diagnosis_active"
	if strings.EqualFold(strings.TrimSpace(role), "agent") {
		col = "is_agent_active"
	}
	row := s.db.QueryRow(
		`SELECT id, name, api_type, base_url, api_key_enc, model, agent_model,
		        is_active, is_diagnosis_active, is_agent_active, updated_at
		 FROM ai_providers
		 ORDER BY ` + col + ` DESC, is_active DESC, id ASC
		 LIMIT 1`,
	)
	var p AIProvider
	var apiType, keyEnc, updated string
	var active, diagActive, agentActive int
	if err := row.Scan(&p.ID, &p.Name, &apiType, &p.BaseURL, &keyEnc, &p.Model, &p.AgentModel,
		&active, &diagActive, &agentActive, &updated); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	s.hydrateProvider(&p, apiType, keyEnc, updated, active, diagActive, agentActive)
	return &p, nil
}

// SaveAIProvider creates or updates an AIProvider.
// activateRole can be "", "none", "all", "diagnosis", or "agent".
// When updating an existing provider with an empty APIKey, the stored encrypted key is preserved.
func (s *Store) SaveAIProvider(p *AIProvider, activateRole string) error {
	p.Name = strings.TrimSpace(p.Name)
	p.APIType = NormalizeAPIType(p.APIType)
	p.BaseURL = strings.TrimRight(strings.TrimSpace(p.BaseURL), "/")
	p.Model = strings.TrimSpace(p.Model)
	p.AgentModel = strings.TrimSpace(p.AgentModel)
	if p.Name == "" || p.BaseURL == "" || p.Model == "" {
		return errors.New("名称、Base URL 与默认模型不能为空")
	}

	role := strings.ToLower(strings.TrimSpace(activateRole))
	now := formatTime(time.Now())

	if p.ID > 0 {
		existing, err := s.GetAIProviderByID(p.ID)
		if err != nil {
			return err
		}
		keyToStore := strings.TrimSpace(p.APIKey)
		if keyToStore == "" {
			keyToStore = existing.APIKey
		}
		keyEnc, err := s.encrypt(keyToStore)
		if err != nil {
			return err
		}

		_, err = s.db.Exec(
			`UPDATE ai_providers
			 SET name = ?, api_type = ?, base_url = ?, api_key_enc = ?, model = ?, agent_model = ?, updated_at = ?
			 WHERE id = ?`,
			p.Name, p.APIType, p.BaseURL, keyEnc, p.Model, p.AgentModel, now, p.ID,
		)
		if err != nil {
			return err
		}
		if role == "all" || role == "diagnosis" || role == "agent" {
			updated, err := s.ActivateAIProviderRole(p.ID, role)
			if err != nil {
				return err
			}
			*p = *updated
			return nil
		}
		updated, err := s.GetAIProviderByID(p.ID)
		if err == nil {
			*p = *updated
		}
		return err
	}

	var count int
	_ = s.db.QueryRow(`SELECT COUNT(1) FROM ai_providers`).Scan(&count)
	if count == 0 && (role == "" || role == "none") {
		role = "all"
	}

	keyEnc, err := s.encrypt(strings.TrimSpace(p.APIKey))
	if err != nil {
		return err
	}
	res, err := s.db.Exec(
		`INSERT INTO ai_providers
		 (name, api_type, base_url, api_key_enc, model, agent_model, is_active, is_diagnosis_active, is_agent_active, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, 0, 0, 0, ?)`,
		p.Name, p.APIType, p.BaseURL, keyEnc, p.Model, p.AgentModel, now,
	)
	if err != nil {
		return err
	}
	id, _ := res.LastInsertId()
	p.ID = id
	if role == "all" || role == "diagnosis" || role == "agent" {
		updated, err := s.ActivateAIProviderRole(p.ID, role)
		if err != nil {
			return err
		}
		*p = *updated
		return nil
	}
	updated, err := s.GetAIProviderByID(p.ID)
	if err == nil {
		*p = *updated
	}
	return err
}

// ActivateAIProviderRole activates provider id for "diagnosis", "agent", or "all" (both).
func (s *Store) ActivateAIProviderRole(id int64, role string) (*AIProvider, error) {
	if _, err := s.GetAIProviderByID(id); err != nil {
		return nil, err
	}
	r := strings.ToLower(strings.TrimSpace(role))
	if r == "" {
		r = "all"
	}
	now := formatTime(time.Now())
	switch r {
	case "diagnosis":
		if _, err := s.db.Exec(`UPDATE ai_providers SET is_diagnosis_active = 0`); err != nil {
			return nil, err
		}
		if _, err := s.db.Exec(`UPDATE ai_providers SET is_diagnosis_active = 1, updated_at = ? WHERE id = ?`, now, id); err != nil {
			return nil, err
		}
	case "agent":
		if _, err := s.db.Exec(`UPDATE ai_providers SET is_agent_active = 0`); err != nil {
			return nil, err
		}
		if _, err := s.db.Exec(`UPDATE ai_providers SET is_agent_active = 1, updated_at = ? WHERE id = ?`, now, id); err != nil {
			return nil, err
		}
	default:
		if _, err := s.db.Exec(`UPDATE ai_providers SET is_active = 0, is_diagnosis_active = 0, is_agent_active = 0`); err != nil {
			return nil, err
		}
		if _, err := s.db.Exec(`UPDATE ai_providers SET is_active = 1, is_diagnosis_active = 1, is_agent_active = 1, updated_at = ? WHERE id = ?`, now, id); err != nil {
			return nil, err
		}
	}
	// Keep legacy is_active synced with either role flag
	_, _ = s.db.Exec(`UPDATE ai_providers SET is_active = CASE WHEN is_diagnosis_active = 1 OR is_agent_active = 1 THEN 1 ELSE 0 END`)
	return s.GetAIProviderByID(id)
}

func (s *Store) DeleteAIProvider(id int64) (*AIProvider, *AIProvider, error) {
	target, err := s.GetAIProviderByID(id)
	if err != nil {
		return nil, nil, err
	}
	if _, err := s.db.Exec(`DELETE FROM ai_providers WHERE id = ?`, id); err != nil {
		return nil, nil, err
	}
	list, err := s.ListAIProviders()
	if err == nil && len(list) > 0 {
		if target.IsDiagnosisActive {
			_, _ = s.ActivateAIProviderRole(list[0].ID, "diagnosis")
		}
		if target.IsAgentActive {
			_, _ = s.ActivateAIProviderRole(list[0].ID, "agent")
		}
	}
	diagP, _ := s.GetActiveAIProviderByRole("diagnosis")
	agentP, _ := s.GetActiveAIProviderByRole("agent")
	return diagP, agentP, nil
}
