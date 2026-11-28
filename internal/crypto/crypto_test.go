package crypto

import (
	"testing"
	"time"
)

func TestCipherRoundTrip(t *testing.T) {
	c, err := NewCipher("unit-test-secret-key-32-bytes!!")
	if err != nil {
		t.Fatalf("NewCipher failed: %v", err)
	}

	secret := "SshP@ssw0rd!#2026"
	enc, err := c.Encrypt(secret)
	if err != nil {
		t.Fatalf("Encrypt failed: %v", err)
	}
	if enc == secret {
		t.Fatalf("expected encrypted value to differ from plaintext")
	}

	dec, err := c.Decrypt(enc)
	if err != nil {
		t.Fatalf("Decrypt failed: %v", err)
	}
	if dec != secret {
		t.Fatalf("Decrypt mismatch: got %q want %q", dec, secret)
	}

	// Legacy plaintext pass-through
	plain, err := c.Decrypt("legacy-plain")
	if err != nil || plain != "legacy-plain" {
		t.Fatalf("expected legacy passthrough, got %q err=%v", plain, err)
	}
}

func TestJWTManagerRoundTrip(t *testing.T) {
	jm := NewJWTManager("super-secret-jwt-key-for-tests", time.Hour)
	tok, err := jm.Generate(42, "xiangyu")
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}
	claims, err := jm.Parse(tok)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if claims.UserID != 42 || claims.Username != "xiangyu" {
		t.Fatalf("unexpected claims: %+v", claims)
	}
}
