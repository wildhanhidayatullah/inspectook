package integration_test

import (
	"database/sql"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"
)

const migrationTestDatabaseName = "inspectook_migration_test"

func TestInitialSchemaMigration(t *testing.T) {
	if os.Getenv("RUN_MIGRATION_INTEGRATION") != "1" {
		t.Skip("set RUN_MIGRATION_INTEGRATION=1 through scripts/test-migrations.sh to run against a disposable PostgreSQL database")
	}

	if !isLoopbackHost(envOrDefault("POSTGRES_HOST", "127.0.0.1")) {
		t.Fatal("migration integration tests may only connect to a loopback PostgreSQL host")
	}
	dsn := postgresURLFromEnv(t)
	assertSafeTestDatabase(t, dsn)

	root := repositoryRoot(t)
	runMigrationCommand(t, root)
	assertInitialSchema(t, dsn)

	// A second invocation must be a successful no-op, not a duplicate schema run.
	runMigrationCommand(t, root)
	assertInitialSchema(t, dsn)
}

func runMigrationCommand(t *testing.T, root string) {
	t.Helper()

	cmd := exec.Command("go", "run", "./cmd/migrate")
	cmd.Dir = root
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("migration command failed: %v\n%s", err, output)
	}
}

func assertSafeTestDatabase(t *testing.T, dsn string) {
	t.Helper()

	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open test database: %v", err)
	}
	defer db.Close()

	var name string
	if err := db.QueryRow("SELECT current_database()").Scan(&name); err != nil {
		t.Fatalf("read current database name: %v", err)
	}
	if name != migrationTestDatabaseName {
		t.Fatalf("refusing to run destructive migration integration test against database %q; expected %q", name, migrationTestDatabaseName)
	}
}

func assertInitialSchema(t *testing.T, dsn string) {
	t.Helper()

	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("open test database: %v", err)
	}
	defer db.Close()

	var version int64
	var dirty bool
	if err := db.QueryRow("SELECT version, dirty FROM public.schema_migrations").Scan(&version, &dirty); err != nil {
		t.Fatalf("read migration version: %v", err)
	}
	if version != 1 || dirty {
		t.Fatalf("migration state = (version=%d, dirty=%t), want (1, false)", version, dirty)
	}

	var tableCount int
	if err := db.QueryRow(`
		SELECT count(*)
		FROM information_schema.tables
		WHERE table_schema = 'public'
		  AND table_name IN ('endpoints', 'deliveries', 'replay_attempts', 'app_settings')
	`).Scan(&tableCount); err != nil {
		t.Fatalf("count application tables: %v", err)
	}
	if tableCount != 4 {
		t.Fatalf("application table count = %d, want 4", tableCount)
	}

	wantIndexes := []string{
		"endpoints_name_ci_uq",
		"endpoints_token_hash_uq",
		"deliveries_received_id_idx",
		"deliveries_endpoint_received_id_idx",
		"deliveries_method_received_id_idx",
		"replay_attempts_delivery_started_id_idx",
	}
	for _, indexName := range wantIndexes {
		var exists bool
		if err := db.QueryRow(`
			SELECT EXISTS (
				SELECT 1
				FROM pg_indexes
				WHERE schemaname = 'public' AND indexname = $1
			)
		`, indexName).Scan(&exists); err != nil {
			t.Fatalf("check index %q: %v", indexName, err)
		}
		if !exists {
			t.Errorf("required index %q was not created", indexName)
		}
	}

	var settingsCount int
	if err := db.QueryRow("SELECT count(*) FROM public.app_settings WHERE singleton_id = 1").Scan(&settingsCount); err != nil {
		t.Fatalf("read singleton app setting: %v", err)
	}
	if settingsCount != 1 {
		t.Fatalf("singleton app_settings row count = %d, want 1", settingsCount)
	}
}

func postgresURLFromEnv(t *testing.T) string {
	t.Helper()

	host := envOrDefault("POSTGRES_HOST", "127.0.0.1")
	portValue := envOrDefault("POSTGRES_PORT", "5432")
	port, err := strconv.Atoi(portValue)
	if err != nil || port < 1 || port > 65535 {
		t.Fatalf("invalid POSTGRES_PORT for integration test")
	}
	name := os.Getenv("POSTGRES_DB")
	user := os.Getenv("POSTGRES_USER")
	password := os.Getenv("POSTGRES_PASSWORD")
	sslMode := envOrDefault("POSTGRES_SSLMODE", "disable")
	if name == "" || user == "" || password == "" {
		t.Fatal("POSTGRES_DB, POSTGRES_USER, and POSTGRES_PASSWORD must be set for integration tests")
	}

	u := url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(user, password),
		Host:   net.JoinHostPort(host, strconv.Itoa(port)),
		Path:   "/" + name,
	}
	query := url.Values{}
	query.Set("sslmode", sslMode)
	u.RawQuery = query.Encode()
	return u.String()
}

func repositoryRoot(t *testing.T) string {
	t.Helper()

	output, err := exec.Command("go", "env", "GOMOD").Output()
	if err != nil {
		t.Fatalf("locate Go module root: %v", err)
	}
	moduleFile := strings.TrimSpace(string(output))
	if moduleFile == "" {
		t.Fatal("go env GOMOD returned an empty path")
	}
	root := filepath.Dir(moduleFile)
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("repository root not found at %s: %v", root, err)
	}
	return root
}

func isLoopbackHost(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func envOrDefault(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
