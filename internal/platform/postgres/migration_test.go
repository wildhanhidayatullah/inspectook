package postgres

import (
	"errors"
	"strings"
	"testing"
)

func TestUpRejectsInvalidDatabaseURLWithoutLeakingCredentials(t *testing.T) {
	const password = "super-secret-password"
	databaseURL := "pgx5://inspectook:" + password + "@%zz/inspectook?sslmode=disable"

	err := Up(databaseURL)
	if err == nil {
		t.Fatal("Up() error = nil, want parse error")
	}

	assertErrorDoesNotContain(t, err, password, "pgx5://", "postgres://")
}

func TestUpRejectsUnsupportedSchemeWithoutLeakingURL(t *testing.T) {
	const password = "super-secret-password"
	databaseURL := "postgres://inspectook:" + password + "@db:5432/inspectook?sslmode=disable"

	err := Up(databaseURL)
	if err == nil {
		t.Fatal("Up() error = nil, want scheme validation error")
	}

	assertErrorDoesNotContain(t, err, password, "postgres://")
}

func TestSanitizeDatabaseErrorRedactsConnectionURLAndPassword(t *testing.T) {
	const password = "super-secret-password"
	databaseURL := "pgx5://inspectook:" + password + "@db:5432/inspectook?sslmode=disable"
	err := errors.New("open migration database pool: cannot parse `postgres://inspectook:xxxxx@db:5432/inspectook?sslmode=disable`: invalid")

	got := sanitizeDatabaseError(err, databaseURL)
	if got == nil {
		t.Fatal("sanitizeDatabaseError() = nil")
	}

	assertErrorDoesNotContain(t, got, password, "pgx5://", "postgres://")
	if !strings.Contains(got.Error(), redactedValue) {
		t.Errorf("sanitized error = %q, want %q", got.Error(), redactedValue)
	}
}

func assertErrorDoesNotContain(t *testing.T, err error, forbidden ...string) {
	t.Helper()

	message := err.Error()
	for _, value := range forbidden {
		if strings.Contains(message, value) {
			t.Errorf("error %q contains forbidden value %q", message, value)
		}
	}
}
