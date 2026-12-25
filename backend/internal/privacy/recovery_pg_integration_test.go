package privacy

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"qiuqiu/internal/matchstate"
)

func TestPostgresDeletionRecoveryIsIdempotentAndNeverClaimsCompletion(t *testing.T) {
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		t.Skip("DATABASE_URL not set")
	}
	ctx := context.Background()
	migrations, err := matchstate.OpenPostgresStore(ctx, databaseURL, "../../migrations")
	if err != nil {
		t.Fatal(err)
	}
	defer migrations.Close()
	store, err := OpenPostgresStore(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	userID := fmt.Sprintf("deletion-recovery-%d", time.Now().UnixNano())
	service := NewService(store)
	requested, err := service.RequestDeletion(ctx, userID, "test")
	if err != nil {
		t.Fatal(err)
	}
	recovered, err := service.RecoverDeletion(ctx, userID)
	if err != nil || recovered.Status != "pending" || recovered.JobID != requested.JobID {
		t.Fatalf("recovered=%+v err=%v", recovered, err)
	}
	repeated, err := service.RecoverDeletion(ctx, userID)
	if err != nil || repeated.Status != "pending" || repeated.JobID != requested.JobID {
		t.Fatalf("repeated=%+v err=%v", repeated, err)
	}
	var status string
	if err := store.pool.QueryRow(ctx, `SELECT status FROM privacy_tombstones WHERE user_id=$1`, userID).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "pending" {
		t.Fatalf("deletion recovery status=%q, want pending", status)
	}
	if _, err := service.RecoverDeletion(ctx, "missing-recovery-user"); err == nil {
		t.Fatal("missing deletion unexpectedly recovered")
	}
	_, _ = store.pool.Exec(context.Background(), `DELETE FROM privacy_tombstones WHERE user_id=$1`, userID)
}
