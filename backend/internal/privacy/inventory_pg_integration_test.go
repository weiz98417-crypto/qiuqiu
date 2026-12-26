package privacy

import (
	"context"
	"os"
	"testing"
	"time"

	"qiuqiu/internal/matchstate"
)

func TestPostgresUserDataInventoryCoversSchemaAndLifecycleBarriers(t *testing.T) {
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		t.Skip("DATABASE_URL not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	migrationStore, err := matchstate.OpenPostgresStore(ctx, databaseURL, "../../migrations")
	if err != nil {
		t.Fatal(err)
	}
	defer migrationStore.Close()
	store, err := OpenPostgresStore(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	registered := map[string]bool{}
	for _, table := range UserDataTables() {
		if registered[table] {
			t.Errorf("duplicate user data inventory entry: %s", table)
		}
		registered[table] = true
	}
	if registered["privacy_tombstones"] {
		t.Error("privacy_tombstones must remain outside the user data purge inventory")
	}
	rows, err := store.pool.Query(ctx, `
		SELECT relation.relname, EXISTS (
			SELECT 1 FROM pg_catalog.pg_trigger lifecycle
			JOIN pg_catalog.pg_proc guard ON guard.oid = lifecycle.tgfoid
			WHERE lifecycle.tgrelid = relation.oid
			  AND lifecycle.tgname = 'user_data_lifecycle'
			  AND lifecycle.tgenabled IN ('O', 'A')
			  AND NOT lifecycle.tgisinternal
			  AND lifecycle.tgtype = 23
			  AND guard.proname = 'enforce_user_data_lifecycle'
			  AND guard.pronamespace = relation.relnamespace
		) AS lifecycle_enabled
		FROM pg_catalog.pg_class relation
		JOIN pg_catalog.pg_namespace namespace ON namespace.oid = relation.relnamespace
		JOIN pg_catalog.pg_attribute ownership ON ownership.attrelid = relation.oid
		WHERE namespace.nspname = current_schema()
		  AND relation.relkind IN ('r', 'p')
		  AND ownership.attname = 'user_id'
		  AND ownership.attnum > 0
		  AND NOT ownership.attisdropped
		ORDER BY relation.relname
	`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	schemaTables := map[string]bool{}
	tombstoneFound := false
	for rows.Next() {
		var table string
		var lifecycleEnabled bool
		if err := rows.Scan(&table, &lifecycleEnabled); err != nil {
			t.Fatal(err)
		}
		if table == "privacy_tombstones" {
			tombstoneFound = true
			continue
		}
		schemaTables[table] = true
		if !registered[table] {
			t.Errorf("user-owned table missing from privacy.UserDataTables: %s", table)
		}
		if !lifecycleEnabled {
			t.Errorf("user-owned table lacks an enabled BEFORE INSERT OR UPDATE lifecycle barrier: %s", table)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !tombstoneFound {
		t.Error("privacy_tombstones is missing from the migrated schema")
	}
	if len(schemaTables) == 0 {
		t.Fatal("migrated schema contains no user-owned business tables")
	}
	for table := range registered {
		if !schemaTables[table] {
			t.Errorf("privacy.UserDataTables entry has no user_id business table in the current schema: %s", table)
		}
	}
	t.Logf("verified %d user-owned tables and lifecycle barriers; privacy_tombstones is the only exception", len(schemaTables))
}
