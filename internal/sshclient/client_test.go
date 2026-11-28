package sshclient

import "testing"

func TestParseHostPort(t *testing.T) {
	cases := []struct {
		in       string
		wantHost string
		wantPort int
		wantNorm string
	}{
		{"192.168.5.12", "192.168.5.12", 22, "192.168.5.12"},
		{"192.168.5.12:22", "192.168.5.12", 22, "192.168.5.12"},
		{"186.244.238.93:9178", "186.244.238.93", 9178, "186.244.238.93:9178"},
		{"[2001:db8::1]:2222", "2001:db8::1", 2222, "[2001:db8::1]:2222"},
		{"ubuntu22", "ubuntu22", 22, "ubuntu22"},
	}

	for _, tc := range cases {
		h, p, _ := ParseHostPort(tc.in)
		if h != tc.wantHost || p != tc.wantPort {
			t.Errorf("ParseHostPort(%q) = (%q, %d), want (%q, %d)", tc.in, h, p, tc.wantHost, tc.wantPort)
		}
		if got := NormalizeServerIP(tc.in); got != tc.wantNorm {
			t.Errorf("NormalizeServerIP(%q) = %q, want %q", tc.in, got, tc.wantNorm)
		}
	}
}

func TestShellQuote(t *testing.T) {
	got := ShellQuote("hello 'world'")
	want := `'hello '"'"'world'"'"''`
	if got != want {
		t.Fatalf("ShellQuote got %q, want %q", got, want)
	}
}
