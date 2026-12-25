package privacy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestDeletionWaitsForParticipantsAndRegistrySurvivesRestart(t *testing.T) {
	registry, err := OpenRegistry(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store := NewMemoryStore()
	unavailable := true
	service := NewService(store).WithRegistry(registry).WithParticipants(Participant{Name: "remote_memory", Purge: func(context.Context, string) error {
		if unavailable {
			return errors.New("provider unavailable with private message")
		}
		return nil
	}})
	requested, err := service.RequestDeletion(context.Background(), "usr_worker", "personal content")
	if err != nil {
		t.Fatal(err)
	}
	if err := service.ProcessDue(context.Background(), 10); err == nil {
		t.Fatal("unavailable participant reported complete")
	}
	status, err := service.StatusByJob(context.Background(), requested.JobID)
	if err != nil || status.Status == "completed" || status.Error != "cleanup_failed" {
		t.Fatalf("status=%+v err=%v", status, err)
	}
	unavailable = false
	if err := service.ProcessDue(context.Background(), 10); err != nil {
		t.Fatal(err)
	}
	manifest, err := registry.Manifest()
	if err != nil || len(manifest.Records) != 1 || manifest.Records[0].Status != "completed" {
		t.Fatalf("manifest=%+v err=%v", manifest, err)
	}
	restarted := NewService(NewMemoryStore()).WithRegistry(registry)
	if err := restarted.ReconcileRegistry(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := restarted.Check(context.Background(), "usr_worker"); !errors.Is(err, ErrDeletionInProgress) {
		t.Fatalf("restart resurrected user: %v", err)
	}
}

func TestLocalDeletionContinuesWhenRemoteUnavailable(t *testing.T) {
	store := NewMemoryStore()
	localPurged := false
	service := NewService(store).WithParticipants(
		Participant{Name: "remote", Purge: func(context.Context, string) error { return errors.New("unavailable") }},
		Participant{Name: "local", Purge: func(context.Context, string) error { localPurged = true; return nil }},
	)
	if _, err := service.RequestDeletion(context.Background(), "usr_remote", "user_request"); err != nil {
		t.Fatal(err)
	}
	_ = service.ProcessDue(context.Background(), 10)
	if !localPurged {
		t.Fatal("remote failure prevented local cleanup")
	}
}

func TestPostgresDeletionRemainsIncompleteWhenRegistryAuthorityDisappearsDuringPurge(t *testing.T) {
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		t.Skip("DATABASE_URL not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	databaseURL = isolatedDeletionWorkerDatabase(t, ctx, databaseURL)
	directory := t.TempDir()
	registry, err := OpenRegistry(directory)
	if err != nil {
		t.Fatal(err)
	}
	store, err := OpenPostgresStore(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	userID := fmt.Sprintf("registry-loss-%d", time.Now().UnixNano())
	purgeCalled := false
	service := NewService(store).WithRegistry(registry).WithParticipants(Participant{Name: "remote_memory", Purge: func(_ context.Context, purgedUserID string) error {
		if purgedUserID != userID {
			return errors.New("unexpected deletion subject")
		}
		purgeCalled = true
		return os.Remove(filepath.Join(directory, ".registry-version"))
	}})
	requested, err := service.RequestDeletion(ctx, userID, "user_request")
	if err != nil {
		t.Fatal(err)
	}
	if err := service.ProcessDue(ctx, 1); err == nil {
		t.Fatal("lost deletion authority must reject completion")
	}
	if !purgeCalled {
		t.Fatal("deletion did not reach its participant")
	}
	status, err := service.StatusByJob(ctx, requested.JobID)
	if err != nil || status.Status != "failed" || !status.CompletedAt.IsZero() || status.Error != "cleanup_failed" {
		t.Fatalf("lost authority reported completion: status=%+v err=%v", status, err)
	}
	if err := service.Check(ctx, userID); !errors.Is(err, ErrDeletionInProgress) {
		t.Fatalf("lost authority released the user barrier: %v", err)
	}
}

func isolatedDeletionWorkerDatabase(t *testing.T, ctx context.Context, databaseURL string) string {
	t.Helper()
	adminPool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(adminPool.Close)
	schema := fmt.Sprintf("privacy_worker_%d", time.Now().UnixNano())
	quotedSchema := pgx.Identifier{schema}.Sanitize()
	if _, err := adminPool.Exec(ctx, "CREATE SCHEMA "+quotedSchema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := adminPool.Exec(cleanupCtx, "DROP SCHEMA "+quotedSchema+" CASCADE"); err != nil {
			t.Errorf("drop isolated privacy worker schema: %v", err)
		}
	})
	if strings.HasPrefix(databaseURL, "postgres://") || strings.HasPrefix(databaseURL, "postgresql://") {
		connectionURL, err := url.Parse(databaseURL)
		if err != nil {
			t.Fatal(err)
		}
		query := connectionURL.Query()
		query.Set("search_path", schema)
		connectionURL.RawQuery = query.Encode()
		databaseURL = connectionURL.String()
	} else {
		databaseURL += " search_path=" + schema
	}
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := pool.Exec(ctx, `CREATE TABLE privacy_tombstones (
		user_id TEXT PRIMARY KEY,
		scope TEXT NOT NULL DEFAULT 'all',
		status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'completed', 'failed')),
		reason TEXT NOT NULL DEFAULT 'user_request',
		requested_at TIMESTAMPTZ NOT NULL DEFAULT now(),
		completed_at TIMESTAMPTZ
	)`); err != nil {
		t.Fatal(err)
	}
	for _, filename := range []string{"016_privacy_lifecycle.sql", "058_privacy_deletion_jobs.sql"} {
		migration, err := os.ReadFile(filepath.Join("../../migrations", filename))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, string(migration)); err != nil {
			t.Fatalf("apply isolated privacy worker migration %s: %v", filename, err)
		}
	}
	return databaseURL
}

type interruptedDeletionStore struct {
	*MemoryStore
	unavailable bool
}

func (store *interruptedDeletionStore) FinishDeletion(ctx context.Context, job DeletionJob) error {
	if store.unavailable {
		return errors.New("completion transaction unavailable")
	}
	return store.MemoryStore.FinishDeletion(ctx, job)
}

func TestRegistryCompletionBeforeStoreCommitKeepsDeletionRetryableAfterRestart(t *testing.T) {
	ctx := context.Background()
	registry, err := OpenRegistry(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store := &interruptedDeletionStore{MemoryStore: NewMemoryStore(), unavailable: true}
	purgeCalls := 0
	participant := Participant{Name: "remote_memory", Purge: func(context.Context, string) error {
		purgeCalls++
		return nil
	}}
	service := NewService(store).WithRegistry(registry).WithParticipants(participant)
	requested, err := service.RequestDeletion(ctx, "usr_commit_interrupted", "user_request")
	if err != nil {
		t.Fatal(err)
	}
	if err := service.ProcessDue(ctx, 1); err == nil {
		t.Fatal("failed completion transaction must remain retryable")
	}
	manifest, err := registry.Manifest()
	if err != nil || len(manifest.Records) != 1 || manifest.Records[0].Status != "completed" {
		t.Fatalf("completion was not persisted before store commit: manifest=%+v err=%v", manifest, err)
	}
	restarted := NewService(store).WithRegistry(registry).WithParticipants(participant)
	if err := restarted.ReconcileRegistry(ctx); err != nil {
		t.Fatal(err)
	}
	if err := restarted.Check(ctx, requested.UserID); !errors.Is(err, ErrDeletionInProgress) {
		t.Fatalf("registry completion released an uncommitted deletion: %v", err)
	}
	store.unavailable = false
	if err := restarted.ProcessDue(ctx, 1); err != nil {
		t.Fatal(err)
	}
	status, err := restarted.StatusByJob(ctx, requested.JobID)
	if err != nil || status.Status != "completed" || purgeCalls != 2 {
		t.Fatalf("restart did not retry and complete deletion: status=%+v calls=%d err=%v", status, purgeCalls, err)
	}
}

func TestRegistryReconcilesCompletionAfterInterruptedFinalWrite(t *testing.T) {
	registry, err := OpenRegistry(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store := NewMemoryStore()
	service := NewService(store).WithRegistry(registry)
	if _, err := service.RequestDeletion(context.Background(), "usr_interrupted", "user_request"); err != nil {
		t.Fatal(err)
	}
	if err := store.ProcessDeletion(context.Background(), "usr_interrupted"); err != nil {
		t.Fatal(err)
	}
	if err := service.ReconcileRegistry(context.Background()); err != nil {
		t.Fatal(err)
	}
	manifest, err := registry.Manifest()
	if err != nil || len(manifest.Records) != 1 || manifest.Records[0].Status != "completed" || manifest.Records[0].CompletedAt.IsZero() {
		t.Fatalf("completion was not repaired: manifest=%+v err=%v", manifest, err)
	}
}

func TestRegistryKeepsOnlyMinimalDeletionIdentity(t *testing.T) {
	registry, err := OpenRegistry(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	service := NewService(NewMemoryStore()).WithRegistry(registry)
	if _, err := service.RequestDeletion(context.Background(), "usr_minimal", "private content"); err != nil {
		t.Fatal(err)
	}
	if err := service.ProcessDue(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	manifest, err := registry.Manifest()
	if err != nil || len(manifest.Records) != 1 {
		t.Fatalf("manifest=%+v err=%v", manifest, err)
	}
	encoded, err := json.Marshal(manifest.Records[0])
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(encoded, &fields); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"jobId", "phase", "identifier", "deviceId", "tokenHash", "error"} {
		if _, exists := fields[key]; exists {
			t.Errorf("long-term registry retains %s", key)
		}
	}
	if fields["userId"] != "usr_minimal" || fields["status"] != "completed" || fields["reasonCode"] != "user_request" {
		t.Fatalf("minimal deletion record = %s", encoded)
	}
}
