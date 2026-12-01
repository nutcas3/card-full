package config

import "testing"

func TestLoadDefaults(t *testing.T) {
	t.Setenv("PORT", "8080")
	t.Setenv("ALLOWED_ORIGINS", "http://localhost:3000,https://ops.example.com")
	t.Setenv("DB_DATABASE", "")
	t.Setenv("DB_USERNAME", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	if cfg.Port != 8080 {
		t.Fatalf("expected port 8080, got %d", cfg.Port)
	}
	if len(cfg.AllowedOrigins) != 2 {
		t.Fatalf("expected two allowed origins, got %v", cfg.AllowedOrigins)
	}
	if cfg.TaxRulesPath == "" || cfg.ISO8583ProfilePath == "" {
		t.Fatal("expected rule and ISO profile paths to be configured")
	}
	if cfg.Database.Database != "full_card" || cfg.Database.Username != "full_card" {
		t.Fatalf("expected project database defaults, got database=%q username=%q", cfg.Database.Database, cfg.Database.Username)
	}
}

func TestLoadRejectsInvalidPort(t *testing.T) {
	t.Setenv("PORT", "invalid")
	if _, err := Load(); err == nil {
		t.Fatal("expected invalid port error")
	}
}
