package matchstate

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func migrationDatabase(t *testing.T) string {
	t.Helper()
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		if os.Getenv("QIUQIU_REQUIRE_POSTGRES") == "1" {
			t.Fatal("DATABASE_URL is required for PostgreSQL release validation")
		}
		t.Skip("DATABASE_URL not set")
	}
	pool, err := pgxpool.New(context.Background(), databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	schema := fmt.Sprintf("release_migration_%d", time.Now().UnixNano())
	if _, err := pool.Exec(context.Background(), "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE") })
	separator := "?"
	if strings.Contains(databaseURL, "?") {
		separator = "&"
	}
	return databaseURL + separator + "search_path=" + schema
}

func writeMigration(t *testing.T, directory, name, contents string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(directory, name), []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestPostgresReleaseRejectsAppliedMigrationDrift(t *testing.T) {
	databaseURL := migrationDatabase(t)
	directory := t.TempDir()
	writeMigration(t, directory, "001_example.sql", "CREATE TABLE release_example (id TEXT PRIMARY KEY);\n")
	store, err := OpenPostgresStore(context.Background(), databaseURL, directory)
	if err != nil {
		t.Fatal(err)
	}
	store.Close()
	writeMigration(t, directory, "001_example.sql", "CREATE TABLE release_example (id TEXT PRIMARY KEY, changed TEXT);\n")
	store, err = OpenPostgresStore(context.Background(), databaseURL, directory)
	if err == nil {
		store.Close()
		t.Fatal("applied migration changes must reject startup")
	}
	if !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("migration failure = %v, want checksum diagnostic", err)
	}
}

func TestPostgresReleaseConcurrentUpgradeAndRepeatedStartupPreserveData(t *testing.T) {
	databaseURL := migrationDatabase(t)
	directory := t.TempDir()
	writeMigration(t, directory, "001_example.sql", "CREATE TABLE release_example (id TEXT PRIMARY KEY);\nINSERT INTO release_example VALUES ('old-data');\n")
	store, err := OpenPostgresStore(context.Background(), databaseURL, directory)
	if err != nil {
		t.Fatal(err)
	}
	store.Close()
	writeMigration(t, directory, "002_expand.sql", "ALTER TABLE release_example ADD COLUMN label TEXT;\nUPDATE release_example SET label = 'preserved';\n")
	errors := make(chan error, 4)
	var workers sync.WaitGroup
	for index := 0; index < 4; index++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			opened, openErr := OpenPostgresStore(context.Background(), databaseURL, directory)
			if openErr == nil {
				defer opened.Close()
				var label string
				openErr = opened.pool.QueryRow(context.Background(), "SELECT label FROM release_example WHERE id='old-data'").Scan(&label)
				if openErr == nil && label != "preserved" {
					openErr = fmt.Errorf("old data was not preserved: %q", label)
				}
			}
			errors <- openErr
		}()
	}
	workers.Wait()
	close(errors)
	for err := range errors {
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestPostgresReleaseUpgradesLegacyHistoryOnlyAgainstApprovedContents(t *testing.T) {
	databaseURL := migrationDatabase(t)
	directory := t.TempDir()
	contents := "CREATE TABLE release_legacy (id TEXT PRIMARY KEY);\n"
	writeMigration(t, directory, "001_legacy.sql", strings.ReplaceAll(contents, "\n", "\r\n"))
	baseline, err := json.Marshal(map[string]string{"001_legacy.sql": fmt.Sprintf("%x", sha256.Sum256([]byte(contents)))})
	if err != nil {
		t.Fatal(err)
	}
	writeMigration(t, directory, "legacy-checksums.json", string(baseline))
	pool, err := pgxpool.New(context.Background(), databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := pool.Exec(context.Background(), "CREATE TABLE schema_migrations (name TEXT PRIMARY KEY, applied_at TIMESTAMPTZ NOT NULL DEFAULT now()); INSERT INTO schema_migrations(name) VALUES ('001_legacy.sql');"+contents); err != nil {
		t.Fatal(err)
	}
	store, err := OpenPostgresStore(context.Background(), databaseURL, directory)
	if err != nil {
		t.Fatal(err)
	}
	store.Close()
	writeMigration(t, directory, "001_legacy.sql", contents+"ALTER TABLE release_legacy ADD COLUMN changed TEXT;\n")
	if _, err := pool.Exec(context.Background(), "UPDATE schema_migrations SET checksum=NULL"); err != nil {
		t.Fatal(err)
	}
	store, err = OpenPostgresStore(context.Background(), databaseURL, directory)
	if err == nil {
		store.Close()
		t.Fatal("legacy history with modified content must reject startup")
	}
}
