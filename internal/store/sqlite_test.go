package store

import (
	"testing"
	"time"

	"github.com/hajimi11451/Linshu-Ops/internal/crypto"
)

func TestStoreSQLiteCRUD(t *testing.T) {
	c, err := crypto.NewCipher("test-encryption-key-for-sqlite!!")
	if err != nil {
		t.Fatalf("NewCipher: %v", err)
	}
	st, err := Open(":memory:", c)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	u := &User{
		Username:     "admin",
		Email:        "admin@example.com",
		PasswordHash: "$2a$10$hash",
	}
	if err := st.CreateUser(u); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	gotU, err := st.GetUserByUsername("admin")
	if err != nil || gotU.ID != u.ID {
		t.Fatalf("GetUserByUsername: got=%+v err=%v", gotU, err)
	}

	cfg := &ComponentConfig{
		UserID:      u.ID,
		ServerIP:    "186.244.238.93:9178",
		Username:    "xiangyu",
		Password:    "super-secret-pass",
		PrivateKey:  "-----BEGIN OPENSSH PRIVATE KEY-----",
		Component:   "system",
		ConfigKey:   ConfigKeySystemMonitor,
		ConfigValue: `{"cpuEnabled":true}`,
		IsVerified:  1,
		IsEnabled:   1,
	}
	if err := st.UpsertConfig(cfg); err != nil {
		t.Fatalf("UpsertConfig: %v", err)
	}

	// Verify DB actually stored encrypted password (not plaintext!)
	var rawPw string
	if err := st.db.QueryRow(`SELECT password_enc FROM component_configs WHERE id = ?`, cfg.ID).Scan(&rawPw); err != nil {
		t.Fatalf("raw query: %v", err)
	}
	if rawPw == "super-secret-pass" {
		t.Fatalf("expected password_enc to be encrypted, got plaintext")
	}

	list, err := st.ListConfigsByUser(u.ID)
	if err != nil || len(list) != 1 || list[0].Password != "super-secret-pass" {
		t.Fatalf("ListConfigsByUser decrypt failed: %+v err=%v", list, err)
	}

	info := &Information{
		UserID:           u.ID,
		ServerIP:         "186.244.238.93:9178",
		Component:        "nginx",
		ErrorSummary:     "502 Bad Gateway",
		AnalysisResult:   "upstream down",
		SuggestedActions: `["restart backend"]`,
		RawLog:           "connect() failed",
		RiskLevel:        "高",
		CreatedAt:        time.Now(),
	}
	if err := st.InsertInfo(info); err != nil {
		t.Fatalf("InsertInfo: %v", err)
	}
	infos, err := st.QueryInfos(InfoFilter{UserID: u.ID, RiskLevel: "高"})
	if err != nil || len(infos) != 1 {
		t.Fatalf("QueryInfos: got %d err=%v", len(infos), err)
	}
}
