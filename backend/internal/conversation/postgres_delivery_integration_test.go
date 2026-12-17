package conversation

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"qiuqiu/internal/matchstate"
)

func TestPostgresDeliveryLedgerMatchesStateMachineContract(t *testing.T) {
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		t.Skip("DATABASE_URL not set")
	}
	ctx := context.Background()
	migrations, err := matchstate.OpenPostgresStore(ctx, databaseURL, "../../migrations")
	if err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	defer migrations.Close()
	store, err := OpenPostgresDeliveryStore(ctx, databaseURL)
	if err != nil {
		t.Fatalf("open delivery store: %v", err)
	}
	defer store.Close()

	now := time.Now().UTC()
	suffix := now.Format("20060102150405.000000000")
	userID := "delivery-user-" + suffix
	matchID := "delivery-match-" + suffix
	ledger := store.For(userID, matchID)
	record := DeliveryRecord{Key: "delivery-" + suffix, DeliveryKey: "client-" + suffix, TraceID: "trace-" + suffix, UserID: userID, MatchID: matchID, Critical: true, ExpiresAt: now.Add(time.Minute), UpdatedAt: now}
	if _, err := ledger.Plan(record); err != nil {
		t.Fatalf("plan: %v", err)
	}
	if found, ok := ledger.FindByDeliveryKey(record.DeliveryKey); !ok || found.Key != record.Key {
		t.Fatalf("find by delivery key = %+v, %v", found, ok)
	}
	duplicate := record
	duplicate.Key = record.Key + "-duplicate"
	duplicate.TraceID = record.TraceID + "-duplicate"
	if _, err := ledger.Plan(duplicate); !errors.Is(err, ErrDeliveryConflict) {
		t.Fatalf("duplicate client delivery key error = %v", err)
	}
	if _, err := ledger.Transition(record.Key, DeliveryTextDelivered, now.Add(time.Millisecond)); err != nil {
		t.Fatalf("text delivery: %v", err)
	}
	if _, err := ledger.Transition(record.Key, DeliveryCompleted, now.Add(2*time.Millisecond)); err != nil {
		t.Fatalf("completion: %v", err)
	}
	if _, err := ledger.Transition(record.Key, DeliveryAudioStarted, now.Add(3*time.Millisecond)); !errors.Is(err, ErrDeliveryConflict) {
		t.Fatalf("terminal transition error = %v", err)
	}
	if pending := ledger.Pending(now); len(pending) != 0 {
		t.Fatalf("completed delivery remained pending: %+v", pending)
	}
}

type postgresRecoverySource struct {
	payload RecoveryPayload
}

func (source postgresRecoverySource) ResolveRecovery(_ context.Context, matchID, traceID string) (RecoveryPayload, error) {
	if source.payload.MatchID != matchID || source.payload.TraceID != traceID {
		return RecoveryPayload{}, ErrRecoverySource
	}
	return source.payload, nil
}

func TestPostgresDeliveryReconnectRecoversCriticalTextOnce(t *testing.T) {
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		t.Skip("DATABASE_URL not set")
	}
	ctx := context.Background()
	migrations, err := matchstate.OpenPostgresStore(ctx, databaseURL, "../../migrations")
	if err != nil {
		t.Fatalf("apply migrations: %v", err)
	}
	defer migrations.Close()
	store, err := OpenPostgresDeliveryStore(ctx, databaseURL)
	if err != nil {
		t.Fatalf("open delivery store: %v", err)
	}
	defer store.Close()

	now := time.Now().UTC()
	suffix := now.Format("20060102150405.000000000")
	userID := "reconnect-user-" + suffix
	matchID := "reconnect-match-" + suffix
	traceID := "reconnect-trace-" + suffix
	ledger := store.For(userID, matchID)
	if _, err := ledger.Plan(DeliveryRecord{
		Key: traceID, DeliveryKey: "goal:" + suffix, TraceID: traceID, UserID: userID, MatchID: matchID,
		Critical: true, State: DeliveryPlanned, ExpiresAt: now.Add(time.Minute), UpdatedAt: now,
	}); err != nil {
		t.Fatalf("plan: %v", err)
	}
	if _, err := ledger.Transition(traceID, DeliveryTextDelivered, now.Add(time.Millisecond)); err != nil {
		t.Fatalf("text delivered: %v", err)
	}
	source := postgresRecoverySource{payload: RecoveryPayload{TraceID: traceID, UserID: userID, MatchID: matchID, Text: "关键进球仍需展示。", DeliveryKey: "goal:" + suffix}}

	firstSession := NewWatchSession(ctx, userID, matchID, Config{}, store.For(userID, matchID))
	recoveries, err := firstSession.Recoveries(ctx, source, now.Add(time.Second))
	if err != nil || len(recoveries) != 1 || recoveries[0].Text != "关键进球仍需展示。" {
		t.Fatalf("first reconnect recoveries = %+v err=%v", recoveries, err)
	}
	firstSession.Close()
	if _, err := ledger.AcknowledgeText(traceID, now.Add(2*time.Millisecond)); err != nil {
		t.Fatalf("ack text: %v", err)
	}
	secondSession := NewWatchSession(ctx, userID, matchID, Config{}, store.For(userID, matchID))
	recoveries, err = secondSession.Recoveries(ctx, source, now.Add(3*time.Second))
	if err != nil || len(recoveries) != 0 {
		t.Fatalf("acknowledged critical text recovered again: %+v err=%v", recoveries, err)
	}
	secondSession.Close()
}
