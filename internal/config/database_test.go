package config

import (
	"net/url"
	"testing"
)

func setRequiredDatabaseEnv(t *testing.T) {
	t.Helper()
	t.Setenv("POSTGRES_DB", "inspectook")
	t.Setenv("POSTGRES_USER", "inspectook")
	t.Setenv("POSTGRES_PASSWORD", "local-testing-password")
}

func TestLoadDatabaseFromEnvDefaults(t *testing.T) {
	setRequiredDatabaseEnv(t)

	got, err := LoadDatabaseFromEnv()
	if err != nil {
		t.Fatalf("LoadDatabaseFromEnv() error = %v", err)
	}

	if got.Host != "db" || got.Port != 5432 || got.SSLMode != "disable" {
		t.Fatalf("unexpected defaults: host=%q port=%d sslmode=%q", got.Host, got.Port, got.SSLMode)
	}
}

func TestMigrationURLEscapesCredentials(t *testing.T) {
	cfg := Database{
		Host:     "db",
		Port:     5432,
		Name:     "inspectook db",
		User:     "user/name",
		Password: "p@ss:/word?",
		SSLMode:  "disable",
	}

	parsed, err := url.Parse(cfg.MigrationURL())
	if err != nil {
		t.Fatalf("url.Parse() error = %v", err)
	}
	if parsed.Scheme != "pgx5" {
		t.Fatalf("scheme = %q, want pgx5", parsed.Scheme)
	}
	if got := parsed.User.Username(); got != cfg.User {
		t.Fatalf("username = %q, want %q", got, cfg.User)
	}
	password, ok := parsed.User.Password()
	if !ok || password != cfg.Password {
		t.Fatalf("password did not round-trip through URL encoding")
	}
	if got := parsed.Query().Get("connect_timeout"); got != "5" {
		t.Fatalf("connect_timeout = %q, want 5", got)
	}
}

func TestLoadDatabaseFromEnvRejectsInvalidValues(t *testing.T) {
	tests := []struct {
		name  string
		key   string
		value string
	}{
		{name: "missing database", key: "POSTGRES_DB", value: ""},
		{name: "missing user", key: "POSTGRES_USER", value: ""},
		{name: "missing password", key: "POSTGRES_PASSWORD", value: ""},
		{name: "invalid port", key: "POSTGRES_PORT", value: "70000"},
		{name: "invalid ssl mode", key: "POSTGRES_SSLMODE", value: "unsafe"},
		{name: "invalid host", key: "POSTGRES_HOST", value: "db host"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setRequiredDatabaseEnv(t)
			t.Setenv("POSTGRES_HOST", "db")
			t.Setenv("POSTGRES_PORT", "5432")
			t.Setenv("POSTGRES_SSLMODE", "disable")
			t.Setenv(tt.key, tt.value)

			if _, err := LoadDatabaseFromEnv(); err == nil {
				t.Fatal("LoadDatabaseFromEnv() error = nil, want validation error")
			}
		})
	}
}
