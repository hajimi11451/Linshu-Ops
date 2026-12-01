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

	// 1. Auto-seed from .env -> both diagnosis and agent bound
	diagP, agentP, err := st.EnsureDefaultAIProvider("https://api.deepseek.com", "sk-secret-1234567890", "deepseek-flash", "deepseek-flash")
	if err != nil || diagP == nil || agentP == nil {
		t.Fatalf("EnsureDefaultAIProvider: %v", err)
	}
	if !diagP.IsDiagnosisActive || !diagP.IsAgentActive || diagP.APIKeyMasked != "sk-sec****7890" {
		t.Fatalf("unexpected seeded provider: %+v", diagP)
	}

	// 2. Add second provider (Gemini) strictly for Log Diagnosis while keeping DeepSeek for Ops Agent!
	p2 := &AIProvider{
		Name:    "Gemini 免费诊断源",
		APIType: "gemini",
		BaseURL: "https://generativelanguage.googleapis.com",
		APIKey:  "AIzaSyTest1234567890",
		Model:   "gemini-2.5-flash",
	}
	if err := st.SaveAIProvider(p2, "diagnosis"); err != nil {
		t.Fatalf("SaveAIProvider p2: %v", err)
	}
	if !p2.IsDiagnosisActive || p2.IsAgentActive || p2.APIType != "gemini" {
		t.Fatalf("expected p2 diagnosis-only active: %+v", p2)
	}

	curDiag, _ := st.GetActiveAIProviderByRole("diagnosis")
	curAgent, _ := st.GetActiveAIProviderByRole("agent")
	if curDiag.ID != p2.ID || curAgent.ID != diagP.ID {
		t.Fatalf("expected independent role bindings diag=%d agent=%d, got diag=%d agent=%d", p2.ID, diagP.ID, curDiag.ID, curAgent.ID)
	}

	// 3. Edit p2 without supplying APIKey -> must preserve original encrypted key & role
	p2Edit := &AIProvider{
		ID:      p2.ID,
		Name:    "Gemini 诊断",
		APIType: "gemini",
		BaseURL: "https://generativelanguage.googleapis.com",
		APIKey:  "",
		Model:   "gemini-2.5-flash-lite",
	}
	if err := st.SaveAIProvider(p2Edit, "none"); err != nil {
		t.Fatalf("update p2: %v", err)
	}
	if p2Edit.APIKey != "AIzaSyTest1234567890" || !p2Edit.IsDiagnosisActive {
		t.Fatalf("key or role lost on update: %+v", p2Edit)
	}

	// 4. Delete active diagnosis provider p2 -> should fall back to seeded p1
	nextDiag, nextAgent, err := st.DeleteAIProvider(p2.ID)
	if err != nil || nextDiag == nil || nextDiag.ID != diagP.ID || nextAgent.ID != diagP.ID {
		t.Fatalf("expected fallback to seeded provider, got diag=%+v agent=%+v err=%v", nextDiag, nextAgent, err)
	}
}
