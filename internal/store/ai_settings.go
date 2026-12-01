package store

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

// AIProvider stores one OpenAI-compatible AI endpoint configuration (with AES-256-GCM encrypted API key).
type AIProvider struct {
	ID           int64     `json:"id"`
	Name         string    `json:"name"`
	BaseURL      string    `json:"baseUrl"`
	APIKey       string    `json:"-"`
	APIKeyMasked string    `json:"apiKeyMasked"`
	HasAPIKey    bool      `json:"hasApiKey"`
	Model        string    `json:"model"`
	AgentModel   string    `json:"agentModel"`
	IsActive     bool      `json:"isActive"`
	UpdatedAt    time.Time `json:"updatedAt"`
}

func (s *Store) migrateAIProviders() error {
	schema := `
CREATE TABLE IF NOT EXISTS ai_providers (
	id          INTEGER PRIMARY KEY AUTOINCREMENT,
	name        TEXT NOT NULL,
	base_url    TEXT NOT NULL,
	api_key_enc TEXT NOT NULL DEFAULT '',
	model       TEXT NOT NULL DEFAULT '',
	agent_model TEXT NOT NULL DEFAULT '',
	is_active   INTEGER NOT NULL DEFAULT 0,
	updated_at  TEXT NOT NULL
);
`
	_, err := s.db.Exec(schema)
	return err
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

func (s *Store) hydrateProvider(p *AIProvider, keyEnc, updated string, active int) {
	p.APIKey = s.decrypt(keyEnc)
	p.HasAPIKey = strings.TrimSpace(p.APIKey) != ""
	p.APIKeyMasked = MaskSecret(p.APIKey)
	p.IsActive = active != 0
	p.UpdatedAt = parseTime(updated)
}

// EnsureDefaultAIProvider seeds the initial active provider from .env if the table is empty.
func (s *Store) EnsureDefaultAIProvider(baseURL, apiKey, model, agentModel string) (*AIProvider, error) {
	list, err := s.ListAIProviders()
	if err != nil {
		return nil, err
	}
	if len(list) > 0 {
		for _, p := range list {
			if p.IsActive {
				return p, nil
			}
		}
		return list[0], nil
	}
	if strings.TrimSpace(baseURL) == "" && strings.TrimSpace(apiKey) == "" {
		return nil, nil
	}
	name := "默认 AI 源"
	if strings.Contains(strings.ToLower(baseURL), "deepseek.com") {
		name = "DeepSeek 官方"
	}
	p := &AIProvider{
		Name:       name,
		BaseURL:    strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		APIKey:     strings.TrimSpace(apiKey),
		Model:      strings.TrimSpace(model),
		AgentModel: strings.TrimSpace(agentModel),
		IsActive:   true,
	}
	if err := s.SaveAIProvider(p, true); err != nil {
		return nil, err
	}
	return p, nil
}

func (s *Store) ListAIProviders() ([]*AIProvider, error) {
	rows, err := s.db.Query(
		`SELECT id, name, base_url, api_key_enc, model, agent_model, is_active, updated_at
		 FROM ai_providers
		 ORDER BY is_active DESC, id ASC`,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]*AIProvider, 0)
	for rows.Next() {
		var p AIProvider
		var keyEnc, updated string
		var active int
		if err := rows.Scan(&p.ID, &p.Name, &p.BaseURL, &keyEnc, &p.Model, &p.AgentModel, &active, &updated); err != nil {
			return nil, err
		}
		s.hydrateProvider(&p, keyEnc, updated, active)
		out = append(out, &p)
	}
	return out, rows.Err()
}

func (s *Store) GetAIProviderByID(id int64) (*AIProvider, error) {
	row := s.db.QueryRow(
		`SELECT id, name, base_url, api_key_enc, model, agent_model, is_active, updated_at
		 FROM ai_providers WHERE id = ?`,
		id,
	)
	var p AIProvider
	var keyEnc, updated string
	var active int
	if err := row.Scan(&p.ID, &p.Name, &p.BaseURL, &keyEnc, &p.Model, &p.AgentModel, &active, &updated); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	s.hydrateProvider(&p, keyEnc, updated, active)
	return &p, nil
}

func (s *Store) GetActiveAIProvider() (*AIProvider, error) {
	row := s.db.QueryRow(
		`SELECT id, name, base_url, api_key_enc, model, agent_model, is_active, updated_at
		 FROM ai_providers WHERE is_active = 1 ORDER BY id DESC LIMIT 1`,
	)
	var p AIProvider
	var keyEnc, updated string
	var active int
	if err := row.Scan(&p.ID, &p.Name, &p.BaseURL, &keyEnc, &p.Model, &p.AgentModel, &active, &updated); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	s.hydrateProvider(&p, keyEnc, updated, active)
	return &p, nil
}

// SaveAIProvider creates or updates an AIProvider.
// When updating an existing provider with an empty APIKey, the stored encrypted key is preserved.
func (s *Store) SaveAIProvider(p *AIProvider, activate bool) error {
	p.Name = strings.TrimSpace(p.Name)
	p.BaseURL = strings.TrimRight(strings.TrimSpace(p.BaseURL), "/")
	p.Model = strings.TrimSpace(p.Model)
	p.AgentModel = strings.TrimSpace(p.AgentModel)
	if p.Name == "" || p.BaseURL == "" || p.Model == "" {
		return errors.New("名称、Base URL 与默认模型不能为空")
	}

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
		if activate {
			if _, err := s.db.Exec(`UPDATE ai_providers SET is_active = 0`); err != nil {
				return err
			}
			p.IsActive = true
		} else {
			p.IsActive = existing.IsActive
		}
		activeInt := 0
		if p.IsActive {
			activeInt = 1
		}
		_, err = s.db.Exec(
			`UPDATE ai_providers
			 SET name = ?, base_url = ?, api_key_enc = ?, model = ?, agent_model = ?, is_active = ?, updated_at = ?
			 WHERE id = ?`,
			p.Name, p.BaseURL, keyEnc, p.Model, p.AgentModel, activeInt, now, p.ID,
		)
		if err != nil {
			return err
		}
		p.APIKey = keyToStore
		p.HasAPIKey = keyToStore != ""
		p.APIKeyMasked = MaskSecret(keyToStore)
		p.UpdatedAt = parseTime(now)
		return nil
	}

	// Insert new provider
	var count int
	_ = s.db.QueryRow(`SELECT COUNT(1) FROM ai_providers`).Scan(&count)
	if count == 0 {
		activate = true
	}
	if activate {
		if _, err := s.db.Exec(`UPDATE ai_providers SET is_active = 0`); err != nil {
			return err
		}
	}
	keyEnc, err := s.encrypt(strings.TrimSpace(p.APIKey))
	if err != nil {
		return err
	}
	activeInt := 0
	if activate {
		activeInt = 1
	}
	res, err := s.db.Exec(
		`INSERT INTO ai_providers (name, base_url, api_key_enc, model, agent_model, is_active, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		p.Name, p.BaseURL, keyEnc, p.Model, p.AgentModel, activeInt, now,
	)
	if err != nil {
		return err
	}
	id, _ := res.LastInsertId()
	p.ID = id
	p.IsActive = activate
	p.HasAPIKey = strings.TrimSpace(p.APIKey) != ""
	p.APIKeyMasked = MaskSecret(p.APIKey)
	p.UpdatedAt = parseTime(now)
	return nil
}

func (s *Store) ActivateAIProvider(id int64) (*AIProvider, error) {
	p, err := s.GetAIProviderByID(id)
	if err != nil {
		return nil, err
	}
	if _, err := s.db.Exec(`UPDATE ai_providers SET is_active = 0`); err != nil {
		return nil, err
	}
	now := formatTime(time.Now())
	if _, err := s.db.Exec(`UPDATE ai_providers SET is_active = 1, updated_at = ? WHERE id = ?`, now, id); err != nil {
		return nil, err
	}
	p.IsActive = true
	p.UpdatedAt = parseTime(now)
	return p, nil
}

func (s *Store) DeleteAIProvider(id int64) (*AIProvider, error) {
	target, err := s.GetAIProviderByID(id)
	if err != nil {
		return nil, err
	}
	if _, err := s.db.Exec(`DELETE FROM ai_providers WHERE id = ?`, id); err != nil {
		return nil, err
	}
	if target.IsActive {
		list, err := s.ListAIProviders()
		if err == nil && len(list) > 0 {
			return s.ActivateAIProvider(list[0].ID)
		}
	}
	active, err := s.GetActiveAIProvider()
	if err != nil {
		return nil, nil
	}
	return active, nil
}
