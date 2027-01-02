package config

import (
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
)

// Load loads and validates application configuration from environment variables.
func Load() (Config, error) {
	database, err := loadDatabase()
	if err != nil {
		return Config{}, fmt.Errorf("load database configuration: %w", err)
	}

	logLevel, err := loadLogLevel()
	if err != nil {
		return Config{}, fmt.Errorf("load logging configuration: %w", err)
	}

	return Config{
		Database: database,
		LogLevel: logLevel,
	}, nil
}

// MigrationURL builds a golang-migrate pgx/v5 URL.
// Callers must not log the returned URL because it contains database credentials.
func (db Database) MigrationURL() string {
	u := url.URL{
		Scheme: "pgx5",
		User:   url.UserPassword(db.User, db.Password),
		Host:   net.JoinHostPort(db.Host, strconv.Itoa(db.Port)),
		Path:   "/" + db.Name,
	}

	query := url.Values{}
	query.Set("sslmode", db.SSLMode)
	query.Set("connect_timeout", "5")

	u.RawQuery = query.Encode()

	return u.String()
}

func loadDatabase() (Database, error) {
	cfg := Database{
		Host:     strings.TrimSpace(envOrDefault("POSTGRES_HOST", "db")),
		Name:     strings.TrimSpace(os.Getenv("POSTGRES_DB")),
		User:     strings.TrimSpace(os.Getenv("POSTGRES_USER")),
		Password: os.Getenv("POSTGRES_PASSWORD"),
		SSLMode:  strings.TrimSpace(envOrDefault("POSTGRES_SSLMODE", "disable")),
	}

	portValue := strings.TrimSpace(envOrDefault("POSTGRES_PORT", "5432"))
	port, err := strconv.Atoi(portValue)
	if err != nil || port < 1 || port > 65535 {
		return Database{}, fmt.Errorf("POSTGRES_PORT must be an integer between 1 and 65535")
	}

	cfg.Port = port

	if cfg.Host == "" || strings.ContainsAny(cfg.Host, " \t\r\n") {
		return Database{}, fmt.Errorf("POSTGRES_HOST must contain a hostname or IP address")
	}
	if cfg.Name == "" {
		return Database{}, fmt.Errorf("POSTGRES_DB is required")
	}
	if cfg.User == "" {
		return Database{}, fmt.Errorf("POSTGRES_USER is required")
	}
	if cfg.Password == "" {
		return Database{}, fmt.Errorf("POSTGRES_PASSWORD is required")
	}
	if !isValidSSLMode(cfg.SSLMode) {
		return Database{}, fmt.Errorf("POSTGRES_SSLMODE must be one of: disable, allow, prefer, require, verify-ca, verify-full")
	}

	return cfg, nil
}

func loadLogLevel() (slog.Level, error) {
	value := strings.ToLower(strings.TrimSpace(envOrDefault("LOG_LEVEL", "info")))

	switch value {
	case "debug":
		return slog.LevelDebug, nil
	case "info":
		return slog.LevelInfo, nil
	case "warn":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		return 0, fmt.Errorf("LOG_LEVEL must be one of: debug, info, warn, error")
	}
}

func envOrDefault(key, fallback string) string {
	value, exists := os.LookupEnv(key)
	if !exists || strings.TrimSpace(value) == "" {
		return fallback
	}

	return value
}

func isValidSSLMode(mode string) bool {
	switch mode {
	case "disable", "allow", "prefer", "require", "verify-ca", "verify-full":
		return true
	default:
		return false
	}
}
