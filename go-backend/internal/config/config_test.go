package config

import "testing"

func TestSecurityDefaults(t *testing.T) {
	t.Setenv("INITIAL_ADMIN_PASSWORD", "")
	t.Setenv("JWT_SECRET", "0123456789abcdef0123456789abcdef")
	t.Setenv("TELEGRAM_WEBHOOK_SECRET", "")
	t.Setenv("INTERNAL_API_TOKEN", "")
	cfg := Load()
	if cfg.InitialAdminPassword != "" {
		t.Fatal("bootstrap must not use a default password")
	}
	if len(cfg.WebhookSecret) != 64 || cfg.WebhookSecret == cfg.JWTSecret || cfg.WebhookSecret == cfg.InternalToken {
		t.Fatal("webhook must have a distinct strong secret")
	}
	if Load().WebhookSecret != cfg.WebhookSecret {
		t.Fatal("derived webhook secret must be stable across restarts")
	}
	t.Setenv("JWT_SECRET", "change-me")
	if Load().WebhookSecret != "" {
		t.Fatal("weak JWT secret must not produce a webhook secret")
	}
}
