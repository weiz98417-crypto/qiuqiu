package matchstate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"qiuqiu/internal/operatorwrite"
)

func TestPostgresFactOutboxRecoveryDoesNotReviveRevokedFacts(t *testing.T) {
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		t.Skip("DATABASE_URL not set")
	}
	ctx := context.Background()
	store, err := OpenPostgresStore(ctx, databaseURL, "../../migrations")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	matchID := "fact-recovery-" + time.Now().UTC().Format("20060102150405.000000000")
	defer store.Reset(matchID)
	store.outboxPublisher = func(MatchEvent) error { return errors.New("unavailable") }
	active, _, err := store.Create(matchID, MatchEvent{EventType: "shot", Period: "first_half", Clock: "10:00", Description: "shot", Confirmed: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.pool.Exec(ctx, `UPDATE outbox_messages SET status='failed' WHERE aggregate_type='match_event' AND payload->>'matchId'=$1`, matchID); err != nil {
		t.Fatal(err)
	}
	result, err := store.RecoverFactOutbox(ctx, matchID, 20)
	if err != nil || result.Requeued != 1 || result.Blocked != 0 {
		t.Fatalf("active outbox recovery=%+v/%v", result, err)
	}
	revoked, _, err := store.RevokeFact(matchID, active.ID, "recovery-test")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.pool.Exec(ctx, `UPDATE outbox_messages SET status='failed' WHERE aggregate_type='match_event' AND payload->>'matchId'=$1`, matchID); err != nil {
		t.Fatal(err)
	}
	result, err = store.RecoverFactOutbox(ctx, matchID, 20)
	if err != nil || result.Requeued != 1 || result.Blocked != 1 {
		t.Fatalf("revoked outbox recovery=%+v/%v", result, err)
	}
	assertFactOutboxState(t, store, active, "failed", 0)
	assertFactOutboxState(t, store, revoked, "pending", 0)
}

func TestPostgresFactOutboxRecoverySkipsBlockedPrefixBeforeLimit(t *testing.T) {
	store, ctx := factRecoveryPostgresStore(t)
	matchID := "fact-recovery-prefix-" + time.Now().UTC().Format("20060102150405.000000000")
	defer store.Reset(matchID)
	store.outboxPublisher = func(MatchEvent) error { return errors.New("unavailable") }
	active, _, err := store.Create(matchID, MatchEvent{EventType: "shot", Period: "first_half", Clock: "10:00", Description: "shot", Confirmed: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.pool.Exec(ctx, `DELETE FROM outbox_messages WHERE payload->>'matchId'=$1`, matchID); err != nil {
		t.Fatal(err)
	}
	for index := 0; index < 21; index++ {
		if _, err := store.pool.Exec(ctx, `INSERT INTO outbox_messages (aggregate_type,aggregate_id,event_type,payload,status,attempts,next_attempt_at)
			VALUES ('match_event',$1,'match_event.changed',jsonb_build_object('id',$2::text,'matchId',$3::text,'factStatus','confirmed','factRevision',0),'failed',10,now())`, fmt.Sprintf("%s-stale-%d", matchID, index), active.ID, matchID); err != nil {
			t.Fatal(err)
		}
	}
	transaction, err := store.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := enqueueMatchEvent(ctx, transaction, active); err != nil {
		_ = transaction.Rollback(ctx)
		t.Fatal(err)
	}
	if err := transaction.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := store.pool.Exec(ctx, `UPDATE outbox_messages SET status='failed',attempts=10 WHERE aggregate_id=$1`, outboxAggregateID(active)); err != nil {
		t.Fatal(err)
	}
	result, err := store.RecoverFactOutbox(ctx, matchID, 1)
	if err != nil || result.Requeued != 1 || result.Blocked != 21 {
		t.Fatalf("blocked prefix starved latest fact=%+v/%v", result, err)
	}
	assertFactOutboxState(t, store, active, "pending", 0)
}

func TestPostgresFactOutboxRecoverySharesOperatorTransaction(t *testing.T) {
	store, ctx := factRecoveryPostgresStore(t)
	service, err := operatorwrite.OpenPostgresService(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	matchID := "fact-recovery-atomic-" + time.Now().UTC().Format("20060102150405.000000000")
	defer store.Reset(matchID)
	store.outboxPublisher = func(MatchEvent) error { return errors.New("unavailable") }
	active, _, err := store.Create(matchID, MatchEvent{EventType: "shot", Period: "first_half", Clock: "10:00", Description: "shot", Confirmed: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.pool.Exec(ctx, `UPDATE outbox_messages SET status='failed',attempts=10 WHERE aggregate_id=$1`, outboxAggregateID(active)); err != nil {
		t.Fatal(err)
	}
	request := operatorwrite.Request{MatchID: matchID, Key: "recover-key", PayloadHash: "recover-hash", Operation: "recovery.fact_outbox.retry", Atomic: true}
	if _, _, err := service.Execute(ctx, request, func(operationCtx context.Context) (operatorwrite.Response, error) {
		if _, err := store.RecoverFactOutbox(operationCtx, matchID, 1); err != nil {
			return operatorwrite.Response{}, err
		}
		return operatorwrite.Response{}, errors.New("fail after recovery")
	}); err == nil {
		t.Fatal("recovery transaction unexpectedly committed")
	}
	assertFactOutboxState(t, store, active, "failed", 10)
	var count int
	if err := store.pool.QueryRow(ctx, `SELECT count(*) FROM idempotency_records WHERE match_id=$1`, matchID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("rolled-back idempotency records=%d/%v", count, err)
	}
	response, replayed, err := service.Execute(ctx, request, func(operationCtx context.Context) (operatorwrite.Response, error) {
		result, err := store.RecoverFactOutbox(operationCtx, matchID, 1)
		if err != nil {
			return operatorwrite.Response{}, err
		}
		return operatorwrite.JSONResponse(202, result)
	})
	if err != nil || replayed || response.StatusCode != 202 {
		t.Fatalf("recovery commit=%+v/%v/%v", response, replayed, err)
	}
	assertFactOutboxState(t, store, active, "pending", 0)
	if _, err := store.pool.Exec(ctx, `UPDATE outbox_messages SET status='failed',attempts=4 WHERE aggregate_id=$1`, outboxAggregateID(active)); err != nil {
		t.Fatal(err)
	}
	repeated, replayed, err := service.Execute(ctx, request, func(context.Context) (operatorwrite.Response, error) {
		t.Fatal("idempotent replay reran outbox recovery")
		return operatorwrite.Response{}, nil
	})
	var originalResult, repeatedResult FactOutboxRecoveryResult
	originalDecode := json.Unmarshal(response.Body, &originalResult)
	repeatedDecode := json.Unmarshal(repeated.Body, &repeatedResult)
	if err != nil || !replayed || originalDecode != nil || repeatedDecode != nil || originalResult != repeatedResult || repeated.StatusCode != response.StatusCode {
		t.Fatalf("recovery replay=%+v/%v/%v", repeated, replayed, err)
	}
	assertFactOutboxState(t, store, active, "failed", 4)
}

func TestPostgresFactPublicationSerializesWithRevocation(t *testing.T) {
	store, ctx := factRecoveryPostgresStore(t)
	matchID := "fact-recovery-publish-" + time.Now().UTC().Format("20060102150405.000000000")
	defer store.Reset(matchID)
	store.outboxPublisher = func(MatchEvent) error { return errors.New("unavailable") }
	active, _, err := store.Create(matchID, MatchEvent{EventType: "shot", Period: "first_half", Clock: "10:00", Description: "shot", Confirmed: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.pool.Exec(ctx, `UPDATE outbox_messages SET next_attempt_at=now() WHERE aggregate_id=$1`, outboxAggregateID(active)); err != nil {
		t.Fatal(err)
	}
	entered := make(chan struct{})
	release := make(chan struct{})
	published := make(chan FactStatus, 3)
	store.outboxPublisher = func(event MatchEvent) error {
		if event.FactStatus == FactStatusConfirmed {
			close(entered)
			select {
			case <-release:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		published <- event.FactStatus
		return nil
	}
	deliveryResult := make(chan error, 1)
	go func() {
		_, err := store.publishOutboxAggregate(ctx, active)
		deliveryResult <- err
	}()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("publisher did not start")
	}
	probe, err := store.pool.Begin(ctx)
	if err != nil {
		close(release)
		t.Fatal(err)
	}
	var acquired bool
	err = probe.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock(hashtextextended($1,0))`, matchID).Scan(&acquired)
	_ = probe.Rollback(ctx)
	if err != nil || acquired {
		close(release)
		t.Fatalf("publication did not hold match mutation lock: acquired=%v/%v", acquired, err)
	}
	revocationResult := make(chan error, 1)
	go func() {
		_, _, err := store.RevokeFactOperator(ctx, matchID, active.FactID, "recovery-test")
		revocationResult <- err
	}()
	select {
	case err := <-revocationResult:
		close(release)
		t.Fatalf("revocation passed in-progress publication=%v", err)
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	for _, result := range []<-chan error{deliveryResult, revocationResult} {
		select {
		case err := <-result:
			if err != nil {
				t.Fatal(err)
			}
		case <-ctx.Done():
			t.Fatal("publication or revocation deadlocked")
		}
	}
	if first, second := <-published, <-published; first != FactStatusConfirmed || second != FactStatusRevoked {
		t.Fatalf("fact notification order=%s/%s", first, second)
	}
	if _, err := store.pool.Exec(ctx, `UPDATE outbox_messages SET status='pending',next_attempt_at=now() WHERE aggregate_id=$1`, outboxAggregateID(active)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.publishOutboxAggregate(ctx, active); err != nil {
		t.Fatal(err)
	}
	select {
	case status := <-published:
		t.Fatalf("stale confirmed frame published after revocation=%s", status)
	default:
	}
}

func factRecoveryPostgresStore(t *testing.T) (*PostgresStore, context.Context) {
	t.Helper()
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		t.Skip("DATABASE_URL not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	store, err := OpenPostgresStore(ctx, databaseURL, "../../migrations")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	return store, ctx
}

func assertFactOutboxState(t *testing.T, store *PostgresStore, event MatchEvent, expectedStatus string, expectedAttempts int) {
	t.Helper()
	var status string
	var attempts int
	if err := store.pool.QueryRow(context.Background(), `SELECT status,attempts FROM outbox_messages WHERE aggregate_type='match_event' AND aggregate_id=$1`, outboxAggregateID(event)).Scan(&status, &attempts); err != nil {
		t.Fatal(err)
	}
	if status != expectedStatus || attempts != expectedAttempts {
		t.Fatalf("fact outbox %s status=%s attempts=%d, want %s/%d", outboxAggregateID(event), status, attempts, expectedStatus, expectedAttempts)
	}
}
