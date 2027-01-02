package main

import (
	"fmt"
	"log/slog"
	"os"

	"github.com/wildhanhidayatullah/inspectook/internal/config"
	"github.com/wildhanhidayatullah/inspectook/internal/platform/logging"
	"github.com/wildhanhidayatullah/inspectook/internal/platform/postgres"
)

func main() {
	if err := run(); err != nil {
		logger := logging.New(slog.LevelInfo).With("component", "migrate")
		logger.Error("migration command failed", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("load application configuration: %w", err)
	}

	logger := logging.New(cfg.LogLevel).With("component", "migrate")

	if err := postgres.Up(cfg.Database.MigrationURL()); err != nil {
		return fmt.Errorf("apply database migration: %w", err)
	}

	logger.Info("migrate: database schema is up to date")

	return nil
}
