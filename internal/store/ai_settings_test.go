package store

import (
	"testing"

	"github.com/hajimi11451/Linshu-Ops/internal/crypto"
)

func TestAIProvidersCRUDAndEncryption(t *testing.T) {
	cipher, err := crypto.NewCipher("test-encryption-secret-for-ai-providers")
	if err != nil {
		t.Fatalf("NewCipher: %v", err)
	}
	st, err := Open(":memory:", cipher)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	// 1. Auto-seed from .env
	seeded, err := st.EnsureDefaultAIProvider("https://api.deepseek.com", "sk-secret-1234567890", "deepseek-flash", "deepseek-flash")
	if err != nil || seeded == nil {
		t.Fatalf("EnsureDefaultAIProvider: %v, %+v", err, seeded)
	}
	if !seeded.IsActive || seeded.Name != "DeepSeek 官方" || seeded.APIKeyMasked != "sk-sec****7890" {
		t.Fatalf("unexpected seeded provider: %+v", seeded)
	}

	// 2. Add second provider (New API / 微光API) and activate it
	p2 := &AIProvider{
		Name:       "微光 API",
		BaseURL:    "https://api.lumeosapi.com/v1/",
		APIKey:     "sk-lumeos-abcdef9999",
		Model:      "deepseek-chat",
		AgentModel: "claude-sonnet-4",
	}
	if err := st.SaveAIProvider(p2, true); err != nil {
		t.Fatalf("SaveAIProvider p2: %v", err)
	}
	if p2.BaseURL != "https://api.lumeosapi.com/v1" || !p2.IsActive {
		t.Fatalf("unexpected p2: %+v", p2)
	}

	// 3. Edit p2 without supplying APIKey -> must preserve original encrypted key
	p2Edit := &AIProvider{
		ID:         p2.ID,
		Name:       "微光 API (主用)",
		BaseURL:    "https://api.lumeosapi.com/v1",
		APIKey:     "",
		Model:      "deepseek-flash",
		AgentModel: "claude-sonnet-4",
	}
	if err := st.SaveAIProvider(p2Edit, false); err != nil {
		t.Fatalf("update p2: %v", err)
	}
	if p2Edit.APIKey != "sk-lumeos-abcdef9999" || !p2Edit.IsActive {
		t.Fatalf("key or active flag lost on update: %+v", p2Edit)
	}

	// 4. Delete active p2 -> should fall back and activate seeded p1
	next, err := st.DeleteAIProvider(p2.ID)
	if err != nil || next == nil || next.ID != seeded.ID || !next.IsActive {
		t.Fatalf("expected fallback to seeded provider, got next=%+v err=%v", next, err)
	}
}
