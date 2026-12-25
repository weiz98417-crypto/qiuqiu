package matchstate

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPostgresRecoveryProjectionPropagatesReadFailuresAndCancellation(t *testing.T) {
	ctx := context.Background()
	store, err := OpenPostgresStore(ctx, migrationDatabase(t), recoveryProjectionMigrations(t))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	matchID := "recovery-projection-match"
	if _, _, err := store.SetConfig(matchID, MatchConfig{HomeTeam: "皇马", AwayTeam: "巴萨", Competition: "联赛", Kickoff: "2023-08-02T12:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	goal, _, err := store.Create(matchID, MatchEvent{EventType: "goal", Period: "first_half", Clock: "12:00", TeamID: "home", Score: Score{Home: 1}, Description: "主队进球", Confirmed: true, Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	elapsed := 780
	if _, err := store.SetClock(matchID, ClockCommand{Action: ClockActionSet, Period: "first_half", ElapsedSeconds: &elapsed}); err != nil {
		t.Fatal(err)
	}
	assertProjection := func(t *testing.T) {
		t.Helper()
		config, events, snapshot, err := store.RecoveryProjection(ctx, matchID)
		if err != nil {
			t.Fatal(err)
		}
		if config.HomeTeam != "皇马" || config.Competition != "联赛" || config.Kickoff != "2023-08-02T12:00:00Z" || len(events) != 1 || events[0].ID != goal.ID || snapshot.Score.Home != 1 || snapshot.MatchClock.ElapsedSeconds != elapsed {
			t.Fatalf("recovery projection config=%+v events=%+v snapshot=%+v", config, events, snapshot)
		}
	}
	assertProjection(t)
	for _, table := range []string{"matches", "match_events", "match_clocks"} {
		t.Run(table, func(t *testing.T) {
			lock, err := store.pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer lock.Rollback(ctx)
			if _, err := lock.Exec(ctx, "LOCK TABLE "+table+" IN ACCESS EXCLUSIVE MODE"); err != nil {
				t.Fatal(err)
			}
			timed, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
			defer cancel()
			_, _, _, err = store.RecoveryProjection(timed, matchID)
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("blocked %s read did not propagate deadline: %v", table, err)
			}
			if err := lock.Rollback(ctx); err != nil {
				t.Fatal(err)
			}
			assertProjection(t)
		})
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, _, err := store.RecoveryProjection(canceled, matchID); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled recovery read=%v", err)
	}
	if _, _, _, err := store.RecoveryProjection(ctx, "missing-match"); err != nil {
		t.Fatalf("missing match should be empty material: %v", err)
	}
	store.Close()
	if _, _, _, err := store.RecoveryProjection(ctx, matchID); err == nil {
		t.Fatal("closed repository returned successful empty material")
	}
}

func recoveryProjectionMigrations(t *testing.T) string {
	t.Helper()
	directory := t.TempDir()
	entries, err := os.ReadDir("../../migrations")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		// Recovery projection does not need vector moments; omit both their
		// table and migrations that alter it.
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") || entry.Name() == "046_embedding_moments.sql" || entry.Name() == "062_embedding_moment_match_attribution.sql" {
			continue
		}
		contents, err := os.ReadFile(filepath.Join("../../migrations", entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(directory, entry.Name()), contents, 0600); err != nil {
			t.Fatal(err)
		}
	}
	return directory
}
