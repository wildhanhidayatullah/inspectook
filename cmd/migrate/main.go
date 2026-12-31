package main

import (
	"fmt"
	"os"

	"github.com/wildhanhidayatullah/inspectook/internal/config"
	"github.com/wildhanhidayatullah/inspectook/internal/platform/postgres"
)

func run() error {
	databaseConfig, err := config.LoadDatabaseFromEnv()
	if err != nil {
		return fmt.Errorf("load database configuration: %w", err)
	}
	if err := postgres.Up(databaseConfig.MigrationURL()); err != nil {
		return fmt.Errorf("apply database migration: %w", err)
	}

	return nil
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "migrate: %v\n", err)
		os.Exit(1)
	}

	fmt.Fprintln(os.Stdout, "migrate: database schema is up to date")
}
