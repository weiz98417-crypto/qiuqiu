package memory

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"qiuqiu/internal/matchstate"
	"qiuqiu/internal/privacy"
)

func TestPostgresBacklogRecoveryIsAuditedAndBlockedByDeletion(t *testing.T) {
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		t.Skip("DATABASE_URL not set")
	}
	ctx := context.Background()
	migrated, err := matchstate.OpenPostgresStore(ctx, databaseURL, "../../migrations")
	if err != nil {
		t.Fatal(err)
	}
	defer migrated.Close()
	records, err := OpenRecords(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer records.Close()
	privacyStore, err := privacy.OpenPostgresStore(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer privacyStore.Close()
	lifecycle := privacy.NewService(privacyStore)
	userID := fmt.Sprintf("backlog-recovery-%d", time.Now().UnixNano())
	payload := []byte(`{"kind":"user_fact","content":"喜欢皇马","importance":0.8,"ledgerSequence":42}`)
	identifier, err := records.PutBacklog(ctx, BacklogEntry{UserID: userID, Payload: payload, NextAttemptAt: time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}
	server, _ := stubMemobaseServer(func(request recordedRequest) (int, []byte) {
		if request.method == http.MethodPost && strings.HasPrefix(request.path, "/api/v1/blobs/insert/") {
			return http.StatusOK, memobaseOK(`"blob-recovery"`)
		}
		return http.StatusOK, memobaseOK(`null`)
	})
	defer server.Close()
	queue := NewQueue(NewMemobase(MemobaseConfig{BaseURL: server.URL, Token: "token"}), records, records,
		WithUserBarrier(func(guarded context.Context, guardedUser string, operation func(context.Context) error) error {
			return lifecycle.WithUser(guarded, guardedUser, operation)
		}),
	)
	result, err := queue.RecoverBacklogEntry(ctx, userID, identifier)
	if err != nil || result.Replayed != 1 {
		t.Fatalf("recovery result=%+v err=%v", result, err)
	}
	var status string
	if err := records.pool.QueryRow(ctx, `SELECT status FROM memory_backlog WHERE id=$1`, identifier).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != "replayed" {
		t.Fatalf("backlog status=%q, want replayed", status)
	}
	if _, err := queue.RecoverBacklogEntry(ctx, userID, identifier); err == nil {
		t.Fatal("replaying a completed backlog unexpectedly succeeded")
	}
	var auditCount int
	if err := records.pool.QueryRow(ctx, `SELECT count(*) FROM memory_extraction_audit WHERE user_id=$1 AND reason_code=$2`, userID, ReasonReplayedFromBacklog).Scan(&auditCount); err != nil {
		t.Fatal(err)
	}
	if auditCount != 1 {
		t.Fatalf("replay audit count=%d, want one", auditCount)
	}
	blockedID, err := records.PutBacklog(ctx, BacklogEntry{UserID: userID, Payload: payload, NextAttemptAt: time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lifecycle.RequestDeletion(ctx, userID, "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := queue.RecoverBacklogEntry(ctx, userID, blockedID); err == nil {
		t.Fatal("deleted user backlog recovery unexpectedly succeeded")
	}
}

func TestPostgresReflectionRecoveryKeepsTaskIdentityAndAuditIdempotent(t *testing.T) {
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		t.Skip("DATABASE_URL not set")
	}
	ctx := context.Background()
	migrated, err := matchstate.OpenPostgresStore(ctx, databaseURL, "../../migrations")
	if err != nil {
		t.Fatal(err)
	}
	defer migrated.Close()
	records, err := OpenRecords(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer records.Close()
	userID := fmt.Sprintf("reflection-recovery-%d", time.Now().UnixNano())
	defer records.ForgetReflectionUser(context.Background(), userID)
	now := time.Now().UTC()
	if err := records.AddReflectionMoment(ctx, Moment{ID: "recovery-moment", UserID: userID, MatchID: "recovery-match", Kind: MomentMatchEvent, Content: "绝杀", Importance: 0.8, LedgerSequence: 9, OccurredAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := records.EndReflectionMatch(ctx, "recovery-match", now); err != nil {
		t.Fatal(err)
	}
	task, claimed, err := records.ClaimReflection(ctx, userID, "", "", now.Add(-time.Minute))
	if err != nil || !claimed {
		t.Fatalf("initial reflection claim=%+v/%v", task, err)
	}
	server := stubQueueServer(&atomic.Int64{})
	defer server.Close()
	queue := NewQueue(NewMemobase(MemobaseConfig{BaseURL: server.URL, Token: "token"}), nil, nil, WithReflectionStore(records))
	status, err := queue.ReflectionRecoveryStatus(ctx, userID)
	if err != nil || status.TaskID != task.ID || status.Status != "retryable" || !status.Retryable {
		t.Fatalf("recovery status=%+v err=%v", status, err)
	}
	result, err := queue.RecoverReflection(ctx, userID, task.ID)
	if err != nil || result.Status == "" {
		t.Fatalf("reflection recovery result=%+v err=%v", result, err)
	}
	if _, err := queue.RecoverReflection(ctx, userID, task.ID); err == nil {
		t.Fatal("completed reflection task unexpectedly recovered twice")
	}
	var audits int
	if err := records.pool.QueryRow(ctx, `SELECT count(*) FROM memory_reflection_audit WHERE user_id=$1`, userID).Scan(&audits); err != nil {
		t.Fatal(err)
	}
	if audits != 1 {
		t.Fatalf("reflection audit count=%d, want one", audits)
	}
}
