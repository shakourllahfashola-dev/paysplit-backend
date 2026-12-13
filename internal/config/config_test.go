package config

import (
	"testing"
	"time"
)

func TestLoadDefaults(t *testing.T) {
	t.Setenv("APP_ENV", "local")
	t.Setenv("JWT_SECRET", "0123456789abcdef0123456789abcdef")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("expected valid default config, got error: %v", err)
	}
	if cfg.Port != 8080 {
		t.Fatalf("expected default port 8080, got %d", cfg.Port)
	}
	if cfg.AccessTokenTTL != 15*time.Minute {
		t.Fatalf("expected 15m access token TTL, got %v", cfg.AccessTokenTTL)
	}
	if !cfg.SeedAdminEnabled {
		t.Fatalf("expected SeedAdminEnabled=true in local env")
	}
}

func TestValidateRejectsShortJWTSecret(t *testing.T) {
	t.Setenv("JWT_SECRET", "too-short")

	if _, err := Load(); err == nil {
		t.Fatal("expected error for short JWT_SECRET")
	}
}

func TestValidateRejectsPlaceholderJWTSecretInProd(t *testing.T) {
	t.Setenv("APP_ENV", "prod")
	t.Setenv("JWT_SECRET", "placeholder_replace_with_at_least_32_bytes_random_secret")

	if _, err := Load(); err == nil {
		t.Fatal("expected error for placeholder JWT_SECRET in prod")
	}
}
