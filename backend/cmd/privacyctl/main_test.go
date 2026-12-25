package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"qiuqiu/internal/matchstate"
	"qiuqiu/internal/memory"
	"qiuqiu/internal/privacy"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestFencedRestoreRequiresExplicitProviderConfiguration(t *testing.T) {
	for _, configuration := range []struct {
		mode, endpoint, token string
		timeout               time.Duration
	}{
		{"unknown", "http://provider", "token", time.Second},
		{"memobase-fenced", "", "token", time.Second},
		{"memobase-fenced", "http://provider", "", time.Second},
		{"memobase-fenced", "http://provider", "token", 0},
	} {
		if _, err := restoreRemote(configuration.mode, configuration.endpoint, configuration.token, configuration.timeout); err == nil {
			t.Fatalf("invalid remote configuration must be refused: %+v", configuration)
		}
	}
}

func TestKnownRemoteProvenanceRejectsLocalOnlyRestoreBeforeConnecting(t *testing.T) {
	registry, err := privacy.OpenRegistry(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.MarkRemoteMemoryConfigured(); err != nil {
		t.Fatal(err)
	}
	for _, verifyOnly := range []bool{false, true} {
		var err error
		if verifyOnly {
			err = verifyConfigured(context.Background(), registry, "postgres://invalid", "never-configured", nil)
		} else {
			err = replayConfigured(context.Background(), registry, "postgres://invalid", "never-configured", "missing", nil)
		}
		if err == nil || !strings.Contains(err.Error(), "does not prove remote memory") {
			t.Fatalf("known remote provenance verify=%v error=%v", verifyOnly, err)
		}
	}
}

func TestLegacyProvenanceRequiresConfiguredMigrationBeforeRelease(t *testing.T) {
	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, ".registry-version"), []byte("1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	registry, err := privacy.OpenRegistry(directory)
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"never-configured", "memobase-fenced"} {
		if err := replayConfigured(context.Background(), registry, "postgres://invalid", mode, "missing", nil); err == nil || !strings.Contains(err.Error(), "provenance") && !strings.Contains(err.Error(), "does not prove") {
			t.Fatalf("legacy replay mode=%q unexpectedly released: %v", mode, err)
		}
		if err := verifyConfigured(context.Background(), registry, "postgres://invalid", mode, nil); err == nil || !strings.Contains(err.Error(), "provenance") && !strings.Contains(err.Error(), "does not prove") {
			t.Fatalf("legacy verify mode=%q unexpectedly released: %v", mode, err)
		}
	}
	before, err := registry.Manifest()
	if err != nil {
		t.Fatal(err)
	}
	if err := execute([]string{"mark-remote-configured", "--registry", directory}); err != nil {
		t.Fatal(err)
	}
	after, err := registry.Manifest()
	if err != nil || after.RemoteMemoryProvenance != privacy.RemoteMemoryConfigured || after.Watermark == before.Watermark {
		t.Fatalf("explicit migration did not bind configured provenance: manifest=%+v error=%v", after, err)
	}
	if err := validateRestoreProvenance(after, "memobase-fenced"); err != nil {
		t.Fatalf("configured provenance rejected fenced verification: %v", err)
	}
	if err := validateRestoreProvenance(after, "never-configured"); err == nil {
		t.Fatal("configured migration allowed local-only restore")
	}
}

func TestLegacyLocalOnlyRestoreWithPostgresRemainsIsolated(t *testing.T) {
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		t.Skip("DATABASE_URL not set")
	}
	ctx := context.Background()
	store, err := matchstate.OpenPostgresStore(ctx, databaseURL, "../../migrations")
	if err != nil {
		t.Fatal(err)
	}
	store.Close()
	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, ".registry-version"), []byte("1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	registry, err := privacy.OpenExistingRegistry(directory)
	if err != nil {
		t.Fatal(err)
	}
	userID := fmt.Sprintf("legacy-isolated-%d", time.Now().UnixNano())
	if err := registry.Put(privacy.RegistryRecord{UserID: userID, RequestedAt: time.Now().UTC(), Status: "pending"}); err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := pool.Exec(ctx, `INSERT INTO user_preferences(user_id,talkativeness) VALUES ($1,'quiet')`, userID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM user_preferences WHERE user_id=$1`, userID)
		_, _ = pool.Exec(context.Background(), `DELETE FROM privacy_tombstones WHERE user_id=$1`, userID)
	})
	if err := replayConfigured(ctx, registry, databaseURL, "never-configured", "../../migrations", nil); err == nil || !strings.Contains(err.Error(), "does not prove") {
		t.Fatalf("legacy local-only replay was not blocked: %v", err)
	}
	var remaining int64
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM user_preferences WHERE user_id=$1`, userID).Scan(&remaining); err != nil || remaining != 1 {
		t.Fatalf("blocked restore changed isolated data: remaining=%d error=%v", remaining, err)
	}
	if err := verifyConfigured(ctx, registry, databaseURL, "never-configured", nil); err == nil {
		t.Fatal("legacy local-only verify allowed release")
	}
}

func TestRestoreReplayRequiresLiveRemoteEvidenceAndStableRegistry(t *testing.T) {
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		t.Skip("DATABASE_URL not set")
	}
	ctx := context.Background()
	store, err := matchstate.OpenPostgresStore(ctx, databaseURL, "../../migrations")
	if err != nil {
		t.Fatal(err)
	}
	store.Close()
	registry, err := privacy.OpenRegistry(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.MarkRemoteMemoryConfigured(); err != nil {
		t.Fatal(err)
	}
	userID := fmt.Sprintf("restore-remote-%d", time.Now().UnixNano())
	if err := registry.Put(privacy.RegistryRecord{UserID: userID, RequestedAt: time.Now().UTC(), Status: "completed"}); err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := pool.Exec(ctx, `INSERT INTO user_preferences(user_id, talkativeness) VALUES ($1,'quiet')`, userID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM privacy_tombstones WHERE user_id=$1`, userID)
	})
	var remoteUserID string
	var deleted, unavailable, dirty, changeRegistry bool
	unavailable = true
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Authorization") != "Bearer restore-token" {
			t.Error("missing provider authorization")
		}
		if unavailable {
			http.Error(response, "not available", http.StatusServiceUnavailable)
			return
		}
		if request.Method == http.MethodDelete {
			remoteUserID = strings.TrimPrefix(request.URL.Path, "/api/v1/users/")
			deleted = true
			fmt.Fprint(response, `{"errno":0,"data":{}}`)
			return
		}
		if strings.HasPrefix(request.URL.Path, "/api/v1/privacy/users/") {
			if changeRegistry {
				if err := registry.Put(privacy.RegistryRecord{UserID: userID + "-new", RequestedAt: time.Now().UTC(), Status: "pending"}); err != nil {
					t.Error(err)
				}
			}
			redisKeys := 0
			if dirty {
				redisKeys = 1
			}
			fmt.Fprintf(response, `{"errno":0,"data":{"contract":"qiuqiu.memobase-erasure.v1","user_id":%q,"state":"completed","fenced":true,"in_flight":0,"database_rows":0,"redis_keys":%d}}`, remoteUserID, redisKeys)
			return
		}
		if request.Method == http.MethodGet && deleted {
			http.Error(response, "absent", http.StatusNotFound)
			return
		}
		t.Error("restore unexpectedly used a creation or write path")
		http.Error(response, "unexpected", http.StatusBadRequest)
	}))
	defer server.Close()
	remote := memory.NewMemobase(memory.MemobaseConfig{BaseURL: server.URL, Token: "restore-token"})
	if err := replayConfigured(ctx, registry, databaseURL, "memobase-fenced", "../../migrations", remote); err == nil {
		t.Fatal("an old completed registry record cannot override unavailable remote evidence")
	}
	var status string
	if err := pool.QueryRow(ctx, `SELECT status FROM privacy_tombstones WHERE user_id=$1`, userID).Scan(&status); err != nil || status != "pending" {
		t.Fatalf("failed remote restore status=%q error=%v", status, err)
	}
	unavailable = false
	if err := replayConfigured(ctx, registry, databaseURL, "memobase-fenced", "../../migrations", remote); err != nil {
		t.Fatalf("verified remote restore: %v", err)
	}
	dirty = true
	if err := verifyConfigured(ctx, registry, databaseURL, "memobase-fenced", remote); err == nil {
		t.Fatal("restored Redis residue must invalidate old successful evidence")
	}
	dirty = false
	changeRegistry = true
	if err := verifyConfigured(ctx, registry, databaseURL, "memobase-fenced", remote); err == nil || !strings.Contains(err.Error(), "registry changed") {
		t.Fatalf("registry change during verification=%v", err)
	}
}

func TestExportRefusesMissingOrUninitializedDeletionRegistry(t *testing.T) {
	directory := t.TempDir()
	for _, registry := range []string{filepath.Join(directory, "missing"), directory} {
		for _, command := range []string{"export", "replay", "verify"} {
			if err := execute([]string{command, "--registry", registry}); err == nil {
				t.Fatalf("%s must reject uninitialized ledger %s", command, registry)
			}
			if _, err := os.Stat(filepath.Join(registry, ".registry-version")); !os.IsNotExist(err) {
				t.Fatalf("%s created an authority marker: %v", command, err)
			}
		}
	}
}

func TestInitExplicitlyCreatesOrReopensDeletionRegistry(t *testing.T) {
	for _, kind := range []string{"missing", "empty", "initialized"} {
		t.Run(kind, func(t *testing.T) {
			directory := t.TempDir()
			if kind == "missing" {
				directory = filepath.Join(directory, "registry")
			}
			if kind == "initialized" {
				registry, err := privacy.OpenRegistry(directory)
				if err != nil {
					t.Fatal(err)
				}
				if err := registry.Put(privacy.RegistryRecord{UserID: "usr_init", RequestedAt: time.Now().UTC(), Status: "completed"}); err != nil {
					t.Fatal(err)
				}
			}
			if err := execute([]string{"init", "--registry", directory}); err != nil {
				t.Fatalf("explicit registry initialization = %v", err)
			}
			marker, err := os.ReadFile(filepath.Join(directory, ".registry-version"))
			if err != nil || string(marker) != "1\n" {
				t.Fatalf("initialized marker = %q/%v", marker, err)
			}
			if err := execute([]string{"init", "--registry", directory}); err != nil {
				t.Fatalf("repeated initialization = %v", err)
			}
		})
	}
}

func TestInitRefusesNonemptyDeletionRegistryWithoutMarker(t *testing.T) {
	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, "deletion.json"), []byte(`{"userId":"usr_previous"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := execute([]string{"init", "--registry", directory}); err == nil {
		t.Fatal("nonempty registry without authority marker must not be initialized")
	}
	if _, err := os.Stat(filepath.Join(directory, ".registry-version")); !os.IsNotExist(err) {
		t.Fatalf("refused initialization created a marker: %v", err)
	}
}

func TestRestoreReplayPurgesLocalDataButDoesNotTrustOldRemoteCompletion(t *testing.T) {
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		t.Skip("DATABASE_URL not set")
	}
	ctx := context.Background()
	store, err := matchstate.OpenPostgresStore(ctx, databaseURL, "../../migrations")
	if err != nil {
		t.Fatal(err)
	}
	store.Close()
	registry, err := privacy.OpenRegistry(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	userID := fmt.Sprintf("restore-eval-%d", time.Now().UnixNano())
	if err := registry.Put(privacy.RegistryRecord{UserID: userID, JobID: privacy.NewJobID(), RequestedAt: time.Now().UTC(), CompletedAt: time.Now().UTC(), Status: "completed", Phase: "online_complete"}); err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := pool.Exec(ctx, `INSERT INTO user_preferences(user_id, talkativeness) VALUES ($1,'quiet')`, userID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM privacy_tombstones WHERE user_id=$1`, userID)
	})
	if err := replayWithMigrations(ctx, registry, databaseURL, "unverified", "../../migrations"); err == nil || !strings.Contains(err.Error(), "remote purge") {
		t.Fatalf("unverified replay = %v, want remote block", err)
	}
	var remaining int64
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM user_preferences WHERE user_id=$1`, userID).Scan(&remaining); err != nil || remaining != 0 {
		t.Fatalf("deleted user data remaining=%d error=%v", remaining, err)
	}
	if err := verify(ctx, registry, databaseURL, "unverified"); err == nil {
		t.Fatal("remote verification must reject old registry completion")
	}
	if err := replayWithMigrations(ctx, registry, databaseURL, "never-configured", "../../migrations"); err != nil {
		t.Fatalf("never configured replay: %v", err)
	}
}
