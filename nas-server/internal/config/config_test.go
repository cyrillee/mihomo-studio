package config

import (
	"testing"
)

func TestLoadRequiresPassword(t *testing.T) {
	t.Setenv("NAS_AUTH_PASSWORD", "")
	if _, err := Load(); err == nil {
		t.Fatal("expected error when NAS_AUTH_PASSWORD is empty")
	}

	t.Setenv("NAS_AUTH_PASSWORD", "   ")
	if _, err := Load(); err == nil {
		t.Fatal("expected error when NAS_AUTH_PASSWORD is whitespace")
	}
}

func TestLoadValidDefaultsAndRandomSecret(t *testing.T) {
	t.Setenv("NAS_AUTH_PASSWORD", "strong-test-pass")
	t.Setenv("NAS_SESSION_SECRET", "")
	t.Setenv("NAS_AUTH_USERNAME", "")

	c1, err := Load()
	if err != nil {
		t.Fatalf("Load() unexpected error: %v", err)
	}
	c2, err := Load()
	if err != nil {
		t.Fatalf("second Load() unexpected error: %v", err)
	}
	if len(c1.SessionSecret) < 32 {
		t.Fatalf("expected >= 32 random secret bytes, got %d", len(c1.SessionSecret))
	}
	if string(c1.SessionSecret) == string(c2.SessionSecret) {
		t.Fatal("expected distinct random session secrets across loads")
	}
	if c1.ValidateMaxBytes != DefaultValidateMaxBytes {
		t.Fatalf("ValidateMaxBytes = %d, want %d", c1.ValidateMaxBytes, DefaultValidateMaxBytes)
	}
	if c1.ValidateMaxConcurrency != 2 {
		t.Fatalf("ValidateMaxConcurrency = %d, want 2", c1.ValidateMaxConcurrency)
	}
}

func TestLoadRejectsInvalidBounds(t *testing.T) {
	t.Setenv("NAS_AUTH_PASSWORD", "strong-test-pass")
	t.Setenv("MIHOMO_VALIDATE_TIMEOUT", "60s")
	if _, err := Load(); err == nil {
		t.Fatal("expected error when timeout exceeds server write budget")
	}

	t.Setenv("MIHOMO_VALIDATE_TIMEOUT", "10s")
	t.Setenv("NAS_VALIDATE_MAX_CONCURRENCY", "99")
	if _, err := Load(); err == nil {
		t.Fatal("expected error when concurrency exceeds cap")
	}

	t.Setenv("NAS_VALIDATE_MAX_CONCURRENCY", "2")
	t.Setenv("NAS_VALIDATE_MAX_BYTES", "999999999")
	if _, err := Load(); err == nil {
		t.Fatal("expected error when max bytes exceeds hard cap")
	}

	t.Setenv("NAS_VALIDATE_MAX_BYTES", "2097152")
	t.Setenv("PORT", "8080")
	t.Setenv("SUB_PORT", "8080")
	if _, err := Load(); err == nil {
		t.Fatal("expected error when PORT equals SUB_PORT")
	}
}
