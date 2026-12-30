package config

import (
	"strings"
	"testing"
)

func TestDPAPIRoundTripAndLegacyPlaintext(t *testing.T) {
	secret := "test-oauth-token-value-12345"
	enc := ProtectSecret(secret)
	if !strings.HasPrefix(enc, dpapiPrefix) {
		t.Fatalf("expected dpapi prefix, got %q", enc)
	}
	if enc == secret || strings.Contains(enc, secret) {
		t.Fatalf("encrypted value leaked plaintext")
	}
	// Protecting an already-protected value is idempotent.
	if enc2 := ProtectSecret(enc); enc2 != enc {
		t.Fatalf("ProtectSecret should be idempotent")
	}
	dec, ok := UnprotectSecret(enc)
	if !ok || dec != secret {
		t.Fatalf("UnprotectSecret = (%q, %v), want (%q, true)", dec, ok, secret)
	}

	// Legacy plaintext passes through unchanged for transparent migration.
	plain, ok := UnprotectSecret("legacy-plain")
	if !ok || plain != "legacy-plain" {
		t.Fatalf("legacy plaintext = (%q, %v)", plain, ok)
	}
	// Empty stays empty.
	if ProtectSecret("") != "" {
		t.Fatalf("empty ProtectSecret should stay empty")
	}
	if d, ok := UnprotectSecret(""); !ok || d != "" {
		t.Fatalf("empty UnprotectSecret = (%q, %v)", d, ok)
	}
	// Corrupt ciphertext fails cleanly.
	if _, ok := UnprotectSecret(dpapiPrefix + "not-valid-dpapi!!!"); ok {
		t.Fatalf("expected error on corrupt DPAPI blob")
	}
}
