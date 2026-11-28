package store

import "testing"

func TestServerAliasesCRUDAndLookup(t *testing.T) {
	st, err := Open(":memory:", nil)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()

	u := &User{Username: "tester", PasswordHash: "hash"}
	if err := st.CreateUser(u); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}

	if err := st.SetServerAlias(u.ID, "127.0.0.1", "HomeNAS 树莓派"); err != nil {
		t.Fatalf("SetServerAlias 1: %v", err)
	}
	if err := st.SetServerAlias(u.ID, "186.244.238.93:9178", "APIRoute 网关"); err != nil {
		t.Fatalf("SetServerAlias 2: %v", err)
	}

	if got := st.GetServerAlias(u.ID, "127.0.0.1"); got != "HomeNAS 树莓派" {
		t.Fatalf("GetServerAlias got %q", got)
	}

	// Exact case-insensitive & unique substring resolution
	if ip := st.FindServerIPByAlias(u.ID, "homenas 树莓派"); ip != "127.0.0.1" {
		t.Fatalf("exact alias match failed: %q", ip)
	}
	if ip := st.FindServerIPByAlias(u.ID, "apiroute"); ip != "186.244.238.93:9178" {
		t.Fatalf("substring alias match failed: %q", ip)
	}

	// Update & clear alias
	if err := st.SetServerAlias(u.ID, "127.0.0.1", "家里 NAS"); err != nil {
		t.Fatalf("update alias: %v", err)
	}
	if got := st.GetServerAlias(u.ID, "127.0.0.1"); got != "家里 NAS" {
		t.Fatalf("updated alias got %q", got)
	}
	if err := st.SetServerAlias(u.ID, "127.0.0.1", "   "); err != nil {
		t.Fatalf("clear alias: %v", err)
	}
	if got := st.GetServerAlias(u.ID, "127.0.0.1"); got != "" {
		t.Fatalf("expected cleared alias, got %q", got)
	}
	all, err := st.ListServerAliases(u.ID)
	if err != nil || len(all) != 1 || all["186.244.238.93:9178"] != "APIRoute 网关" {
		t.Fatalf("unexpected ListServerAliases: %+v, err=%v", all, err)
	}
}
