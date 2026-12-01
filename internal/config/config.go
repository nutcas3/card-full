package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

type DatabaseConfig struct {
	Host     string
	Port     string
	Database string
	Username string
	Password string
	Schema   string
}

func (d DatabaseConfig) DSN() string {
	return fmt.Sprintf("postgres://%s:%s@%s:%s/%s?sslmode=disable&search_path=%s", d.Username, d.Password, d.Host, d.Port, d.Database, d.Schema)
}

type Config struct {
	Port               int
	AppEnv             string
	AllowedOrigins     []string
	Database           DatabaseConfig
	TaxRulesPath       string
	ISO8583ProfilePath string
	MigrationsPath     string
	ShutdownTimeout    time.Duration
}

func Load() (Config, error) {
	port, err := strconv.Atoi(envOr("PORT", "8080"))
	if err != nil || port <= 0 || port > 65535 {
		return Config{}, fmt.Errorf("invalid PORT %q", envOr("PORT", "8080"))
	}

	shutdownTimeout, err := time.ParseDuration(envOr("SHUTDOWN_TIMEOUT", "5s"))
	if err != nil {
		return Config{}, fmt.Errorf("invalid SHUTDOWN_TIMEOUT: %w", err)
	}

	cfg := Config{
		Port:           port,
		AppEnv:         envOr("APP_ENV", "development"),
		AllowedOrigins: splitCSV(envOr("ALLOWED_ORIGINS", "http://localhost:3000")),
		Database: DatabaseConfig{
			Host:     envOr("BLUEPRINT_DB_HOST", "localhost"),
			Port:     envOr("BLUEPRINT_DB_PORT", "5432"),
			Database: envOr("BLUEPRINT_DB_DATABASE", "database"),
			Username: envOr("BLUEPRINT_DB_USERNAME", "user"),
			Password: envOr("BLUEPRINT_DB_PASSWORD", "password"),
			Schema:   envOr("BLUEPRINT_DB_SCHEMA", "public"),
		},
		TaxRulesPath:       envOr("TAX_RULES_PATH", "configs/tax_rules"),
		ISO8583ProfilePath: envOr("ISO8583_PROFILE_PATH", "configs/iso8583"),
		MigrationsPath:     envOr("MIGRATIONS_PATH", "migrations"),
		ShutdownTimeout:    shutdownTimeout,
	}

	return cfg, nil
}

func envOr(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

func splitCSV(value string) []string {
	parts := strings.Split(value, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}
