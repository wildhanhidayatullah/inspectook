package config

import (
	"log/slog"
	"net/url"
	"strings"
	"testing"
)

func TestLoadDefaults(t *testing.T) {
	setRequiredDatabaseEnv(t)

	t.Setenv("POSTGRES_HOST", "")
	t.Setenv("POSTGRES_PORT", "")
	t.Setenv("POSTGRES_SSLMODE", "")
	t.Setenv("LOG_LEVEL", "")

	got, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if got.Database.Host != "db" {
		t.Errorf("database host = %q, want %q", got.Database.Host, "db")
	}

	if got.Database.Port != 5432 {
		t.Errorf("database port = %d, want 5432", got.Database.Port)
	}

	if got.LogLevel != slog.LevelInfo {
		t.Errorf("log level = %v, want %v", got.LogLevel, slog.LevelInfo)
	}
}

func TestLoadLogLevels(t *testing.T) {
	tests := []struct {
		name  string
		value string
		want  slog.Level
	}{
		{name: "debug", value: "debug", want: slog.LevelDebug},
		{name: "info", value: "info", want: slog.LevelInfo},
		{name: "warn", value: "warn", want: slog.LevelWarn},
		{name: "error", value: "error", want: slog.LevelError},
		{name: "uppercase", value: "DEBUG", want: slog.LevelDebug},
		{name: "whitespace", value: " info ", want: slog.LevelInfo},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setRequiredDatabaseEnv(t)
			t.Setenv("POSTGRES_HOST", "db")
			t.Setenv("POSTGRES_PORT", "5432")
			t.Setenv("POSTGRES_SSLMODE", "disable")
			t.Setenv("LOG_LEVEL", tt.value)

			got, err := Load()
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}

			if got.LogLevel != tt.want {
				t.Errorf("log level = %v, want %v", got.LogLevel, tt.want)
			}
		})
	}
}

func TestLoadRejectsInvalidLogLevel(t *testing.T) {
	setRequiredDatabaseEnv(t)

	t.Setenv("POSTGRES_HOST", "db")
	t.Setenv("POSTGRES_PORT", "5432")
	t.Setenv("POSTGRES_SSLMODE", "disable")
	t.Setenv("LOG_LEVEL", "trace")

	_, err := Load()
	if err == nil {
		t.Fatal("Load() error = nil, want validation error")
	}
	if !strings.Contains(err.Error(), "LOG_LEVEL") {
		t.Fatalf("Load() error = %q, want error mentioning LOG_LEVEL", err.Error())
	}
}

func TestLoadCustomValues(t *testing.T) {
	t.Setenv("POSTGRES_HOST", "database.internal")
	t.Setenv("POSTGRES_PORT", "6543")
	t.Setenv("POSTGRES_DB", "customdb")
	t.Setenv("POSTGRES_USER", "customuser")
	t.Setenv("POSTGRES_PASSWORD", "custom-password")
	t.Setenv("POSTGRES_SSLMODE", "require")
	t.Setenv("LOG_LEVEL", "debug")

	got, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	wantDatabase := Database{
		Host:     "database.internal",
		Port:     6543,
		Name:     "customdb",
		User:     "customuser",
		Password: "custom-password",
		SSLMode:  "require",
	}
	if got.Database != wantDatabase {
		t.Errorf("database config = %+v, want %+v", got.Database, wantDatabase)
	}
	if got.LogLevel != slog.LevelDebug {
		t.Errorf("log level = %v, want %v", got.LogLevel, slog.LevelDebug)
	}
}

func setRequiredDatabaseEnv(t *testing.T) {
	t.Helper()
	t.Setenv("POSTGRES_DB", "inspectook")
	t.Setenv("POSTGRES_USER", "inspectook")
	t.Setenv("POSTGRES_PASSWORD", "local-testing-password")
}

func TestLoadDatabaseDefaults(t *testing.T) {
	setRequiredDatabaseEnv(t)

	got, err := loadDatabase()
	if err != nil {
		t.Fatalf("loadDatabase() error = %v", err)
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

func TestLoadDatabaseRejectsInvalidValues(t *testing.T) {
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

			if _, err := loadDatabase(); err == nil {
				t.Fatal("loadDatabase() error = nil, want validation error")
			}
		})
	}
}
