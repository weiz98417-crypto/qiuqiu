package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"testing"
	"time"

	"qiuqiu/internal/config"
	"qiuqiu/internal/matchstate"
	"qiuqiu/internal/operatorauth"
	"qiuqiu/internal/operatorwrite"

	"github.com/jackc/pgx/v5/pgxpool"
)

type postgresRecoveryAuditDirectory struct {
	*operatorauth.PostgresStore
	failAt int
	calls  int
}

func (directory *postgresRecoveryAuditDirectory) AppendAudit(ctx context.Context, operator, action, object string) error {
	directory.calls++
	if directory.calls == directory.failAt {
		return errors.New("audit unavailable")
	}
	return directory.PostgresStore.AppendAudit(ctx, operator, action, object)
}

func TestPostgresRecoveryWriteRollsBackFactRetryAndAuditTogether(t *testing.T) {
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		t.Skip("DATABASE_URL not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	store, err := matchstate.OpenPostgresStore(ctx, databaseURL, "../../migrations")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	operators, err := operatorauth.OpenPostgresStore(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer operators.Close()
	writes, err := operatorwrite.OpenPostgresService(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer writes.Close()
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	fixtureID := fmt.Sprintf("recovery-audit-%d", time.Now().UnixNano())
	matchID, operatorName, token := fixtureID+"-match", fixtureID+"-operator", fixtureID+"-token"
	path := "/api/console/recovery/matches/" + matchID + "/fact-outbox"
	scope := "recovery:fact_outbox:" + operatorName
	defer store.Reset(matchID)
	defer func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM idempotency_records WHERE match_id=$1`, scope)
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM operator_audit WHERE operator_name=$1`, operatorName)
		_, _ = operators.Delete(cleanupCtx, operatorName)
	}()
	if _, err := operators.Seed(ctx, operatorName, token, operatorauth.RoleDirector); err != nil {
		t.Fatal(err)
	}
	store.SetEventObserver(func(matchstate.MatchEvent) error { return errors.New("publisher unavailable") })
	if _, _, err := store.Create(matchID, matchstate.MatchEvent{EventType: "shot", Period: "first_half", Clock: "10:00", Description: "shot", Confirmed: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE outbox_messages SET status='failed',attempts=10 WHERE aggregate_type='match_event' AND payload->>'matchId'=$1`, matchID); err != nil {
		t.Fatal(err)
	}
	directory := &postgresRecoveryAuditDirectory{PostgresStore: operators, failAt: 2}
	cfg := &config.Config{Environment: "development"}
	handler := handleConsoleAPI(consoleAPI{
		cfg: cfg, authz: newOperatorAuthz(cfg, directory), operators: directory,
		matches: store, writes: writes,
	})
	request := consoleRequest{method: http.MethodPost, path: path, body: `{"limit":1}`, token: token, idempotencyKey: "retry", handler: handler}
	failed := doConsoleRequest(t, request)
	if failed.Code != http.StatusInternalServerError {
		t.Fatalf("failed audit status=%d body=%s", failed.Code, failed.Body)
	}
	assertRecoveryAuditState(t, ctx, pool, matchID, operatorName, scope, "failed", 10, 1, 0)
	var failedAction string
	if err := pool.QueryRow(ctx, `SELECT action FROM operator_audit WHERE operator_name=$1`, operatorName).Scan(&failedAction); err != nil || failedAction != "recovery.fact_outbox.retry.failed_attempt" {
		t.Fatalf("rollback attempt audit=%q err=%v", failedAction, err)
	}

	directory.failAt = 0
	success := doConsoleRequest(t, request)
	if success.Code != http.StatusAccepted {
		t.Fatalf("recovery commit status=%d body=%s", success.Code, success.Body)
	}
	assertRecoveryAuditState(t, ctx, pool, matchID, operatorName, scope, "pending", 0, 3, 1)
	if _, err := pool.Exec(ctx, `UPDATE outbox_messages SET status='failed',attempts=4 WHERE aggregate_type='match_event' AND payload->>'matchId'=$1`, matchID); err != nil {
		t.Fatal(err)
	}
	replayed := doConsoleRequest(t, request)
	var originalResult, repeatedResult matchstate.FactOutboxRecoveryResult
	originalErr := json.Unmarshal(success.Body.Bytes(), &originalResult)
	repeatedErr := json.Unmarshal(replayed.Body.Bytes(), &repeatedResult)
	if replayed.Code != http.StatusAccepted || replayed.Header().Get("Idempotency-Replayed") != "true" || originalErr != nil || repeatedErr != nil || repeatedResult != originalResult {
		t.Fatalf("recovery replay status=%d replayed=%s body=%s", replayed.Code, replayed.Header().Get("Idempotency-Replayed"), replayed.Body)
	}
	assertRecoveryAuditState(t, ctx, pool, matchID, operatorName, scope, "failed", 4, 3, 1)
}

func assertRecoveryAuditState(t *testing.T, ctx context.Context, pool *pgxpool.Pool, matchID, operatorName, scope, expectedStatus string, expectedAttempts, expectedAudits, expectedRecords int) {
	t.Helper()
	var status string
	var attempts, audits, records int
	if err := pool.QueryRow(ctx, `SELECT status,attempts FROM outbox_messages WHERE aggregate_type='match_event' AND payload->>'matchId'=$1`, matchID).Scan(&status, &attempts); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM operator_audit WHERE operator_name=$1`, operatorName).Scan(&audits); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM idempotency_records WHERE match_id=$1`, scope).Scan(&records); err != nil {
		t.Fatal(err)
	}
	if status != expectedStatus || attempts != expectedAttempts || audits != expectedAudits || records != expectedRecords {
		t.Fatalf("recovery state=%s/%d audits=%d records=%d, want %s/%d audits=%d records=%d", status, attempts, audits, records, expectedStatus, expectedAttempts, expectedAudits, expectedRecords)
	}
}
