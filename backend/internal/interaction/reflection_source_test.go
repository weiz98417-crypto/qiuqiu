package interaction

import (
	"context"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"qiuqiu/internal/matchstate"
)

func TestReflectionRecoveryPagesOnlyEligibleTurns(t *testing.T) {
	ledger := NewMemoryLedger()
	now := time.Now().UTC()
	for _, event := range []Event{
		{ID: "a", Kind: KindTurnPlanned, UserID: "u1", MatchID: "m1", CreatedAt: now},
		{ID: "b", Kind: KindTurnPlanned, UserID: "u2", MatchID: "m1", CreatedAt: now},
		{ID: "stale", Kind: KindTurnPlanned, UserID: "u1", MatchID: "m1", CreatedAt: now, Stale: true},
		{ID: "signal", Kind: KindSignal, UserID: "u1", MatchID: "m1", CreatedAt: now},
		{ID: "expired", Kind: KindTurnPlanned, UserID: "u1", MatchID: "m1", CreatedAt: now, ExpiresAt: now.Add(-time.Second)},
	} {
		if _, err := ledger.Append(context.Background(), event); err != nil {
			t.Fatal(err)
		}
	}
	first, err := ledger.RecoveryEvents(context.Background(), "", 1)
	if err != nil || len(first.Events) != 1 || first.Events[0].ID != "a" || first.NextCursor == "" {
		t.Fatalf("first = %+v, %v", first, err)
	}
	second, err := ledger.RecoveryEvents(context.Background(), first.NextCursor, 1)
	if err != nil || len(second.Events) != 1 || second.Events[0].ID != "b" || second.NextCursor != "" {
		t.Fatalf("second = %+v, %v", second, err)
	}
}

func TestReflectionRecoveryRejectsInvalidCursorAndCancellation(t *testing.T) {
	ledger := NewMemoryLedger()
	if _, err := ledger.RecoveryEvents(context.Background(), "invalid-cursor", 10); !errors.Is(err, ErrInvalidCursor) {
		t.Fatalf("invalid cursor error = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ledger.RecoveryEvents(ctx, "", 10); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation error = %v", err)
	}
}

func TestPostgresReflectionRecoveryFiltersDeletionAndResumesPages(t *testing.T) {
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
	ledger, err := OpenPostgresLedger(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer ledger.Close()
	now := time.Now().UTC().Truncate(time.Microsecond)
	prefix := "recovery-" + now.Format("20060102150405.000000000") + "-"
	t.Cleanup(func() {
		_, _ = ledger.pool.Exec(context.Background(), `DELETE FROM interaction_ledger WHERE match_id=$1`, prefix+"match")
		_, _ = ledger.pool.Exec(context.Background(), `DELETE FROM privacy_tombstones WHERE user_id LIKE $1`, prefix+"%")
	})
	for _, name := range []string{"a", "b", "pending", "failed", "completed", "stale", "expired", "signal"} {
		event := Event{ID: prefix + name, Kind: KindTurnPlanned, UserID: prefix + name, MatchID: prefix + "match", CreatedAt: now}
		if name == "stale" {
			event.Stale = true
		}
		if name == "expired" {
			event.ExpiresAt = now.Add(-time.Second)
		}
		if name == "signal" {
			event.Kind = KindSignal
		}
		if _, err := ledger.Append(ctx, event); err != nil {
			t.Fatal(err)
		}
	}
	for _, status := range []string{"pending", "failed", "completed"} {
		if _, err := ledger.pool.Exec(ctx, `INSERT INTO privacy_tombstones(user_id,status) VALUES($1,$2)`, prefix+status, status); err != nil {
			t.Fatal(err)
		}
	}
	var cursor string
	var recoveredIDs []string
	for {
		page, err := ledger.RecoveryEvents(ctx, cursor, 1)
		if err != nil {
			t.Fatal(err)
		}
		for _, event := range page.Events {
			if strings.HasPrefix(event.ID, prefix) {
				recoveredIDs = append(recoveredIDs, event.ID)
			}
		}
		if page.NextCursor == "" {
			break
		}
		if page.NextCursor == cursor {
			t.Fatal("recovery cursor did not advance")
		}
		cursor = page.NextCursor
	}
	if want := []string{prefix + "a", prefix + "b"}; !reflect.DeepEqual(recoveredIDs, want) {
		t.Fatalf("recovered IDs = %v, want %v", recoveredIDs, want)
	}
}
