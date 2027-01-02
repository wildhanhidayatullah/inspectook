package config

import "log/slog"

// Config contains the application-wide configuration.
type Config struct {
	Database Database
	LogLevel slog.Level
}

// Database contains the connection settings shared by the migration job and the application processes.
type Database struct {
	Host     string
	Port     int
	Name     string
	User     string
	Password string
	SSLMode  string
}
