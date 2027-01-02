package postgres

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/wildhanhidayatullah/inspectook/migrations"

	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/source/iofs"

	_ "github.com/jackc/pgx/v5/stdlib"

	pgxmigrate "github.com/golang-migrate/migrate/v4/database/pgx/v5"
)

const redactedValue = "[REDACTED]"

var connectionURLPattern = regexp.MustCompile("(?i)\\b(?:pgx5?|postgres(?:ql)?)://[^\\s\"'`]+")

func Up(databaseURL string) (err error) {
	defer func() {
		err = sanitizeDatabaseError(err, databaseURL)
	}()

	source, err := iofs.New(migrations.Files, ".")
	if err != nil {
		return fmt.Errorf("initialize embedded migration source: %w", err)
	}

	stdlibURL, err := pgxURL(databaseURL)
	if err != nil {
		_ = source.Close()
		return fmt.Errorf("parse migration database URL: %w", err)
	}

	database, err := sql.Open("pgx", stdlibURL)
	if err != nil {
		_ = source.Close()
		return fmt.Errorf("open migration database pool: %w", err)
	}

	databaseDriver, err := pgxmigrate.WithInstance(database, newMigrationDriverConfig())
	if err != nil {
		_ = source.Close()
		_ = database.Close()
		return fmt.Errorf("initialize pgx migration driver: %w", err)
	}

	migrator, err := migrate.NewWithInstance("iofs", source, "pgx5", databaseDriver)
	if err != nil {
		_ = source.Close()
		_ = databaseDriver.Close()
		_ = database.Close()
		return fmt.Errorf("initialize migration engine: %w", err)
	}

	upErr := migrator.Up()
	if errors.Is(upErr, migrate.ErrNoChange) {
		upErr = nil
	} else if upErr != nil {
		upErr = fmt.Errorf("run up migration: %w", upErr)
	}

	sourceErr, databaseErr := migrator.Close()
	if sourceErr != nil {
		sourceErr = fmt.Errorf("close migration source: %w", sourceErr)
	}
	if databaseErr != nil {
		databaseErr = fmt.Errorf("close migration database driver: %w", databaseErr)
	}

	return errors.Join(upErr, sourceErr, databaseErr)
}

func sanitizeDatabaseError(err error, databaseURL string) error {
	if err == nil {
		return nil
	}

	message := err.Error()
	sanitized := connectionURLPattern.ReplaceAllString(message, redactedValue)

	if parsed, parseErr := url.Parse(databaseURL); parseErr == nil {
		if password, ok := parsed.User.Password(); ok && password != "" {
			sanitized = strings.ReplaceAll(sanitized, password, redactedValue)
		}
	}

	if sanitized == message {
		return err
	}

	return errors.New(sanitized)
}

func pgxURL(databaseURL string) (string, error) {
	u, err := url.Parse(databaseURL)
	if err != nil {
		return "", err
	}

	if u.Scheme != "pgx5" {
		return "", fmt.Errorf("expected pgx5 URL scheme")
	}

	u.Scheme = "postgres"

	return u.String(), nil
}

func newMigrationDriverConfig() *pgxmigrate.Config {
	return &pgxmigrate.Config{
		MultiStatementEnabled: true,
		MultiStatementMaxSize: pgxmigrate.DefaultMultiStatementMaxSize,
		StatementTimeout:      30 * time.Second,
	}
}
