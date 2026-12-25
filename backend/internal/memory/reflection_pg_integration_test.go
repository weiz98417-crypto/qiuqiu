package memory

import (
	"context"
	"fmt"
	"os"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"qiuqiu/internal/matchstate"
)

func TestPostgresReflectionRestartsAndConsumesOnlyClaimedMaterial(t *testing.T) {
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		t.Skip("DATABASE_URL not set")
	}
	ctx := context.Background()
	migrated, err := matchstate.OpenPostgresStore(ctx, databaseURL, "../../migrations")
	if err != nil {
		t.Fatal(err)
	}
	migrated.Close()
	first, err := OpenRecords(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	userID := fmt.Sprintf("reflection-contract-%d", time.Now().UnixNano())
	now := time.Now().UTC()
	firstMoment := Moment{ID: "first", UserID: userID, MatchID: "match-1", Content: "绝杀", Kind: MomentMatchEvent, Importance: 0.8, LedgerSequence: 42, OccurredAt: now}
	if err := first.AddReflectionMoment(ctx, firstMoment); err != nil {
		t.Fatal(err)
	}
	if err := first.EndReflectionMatch(ctx, "match-1", now); err != nil {
		t.Fatal(err)
	}
	task, claimed, err := first.ClaimReflection(ctx, userID, "", "", now)
	if err != nil || !claimed {
		t.Fatalf("claim = %+v/%v", task, err)
	}
	first.Close()
	second, err := OpenRecords(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	defer second.ForgetReflectionUser(context.Background(), userID)
	users, err := second.ReflectionUsers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !containsString(users, userID) {
		t.Fatalf("user missing after restart: %v", users)
	}
	if _, duplicate, err := second.ClaimReflection(ctx, userID, "", "", now.Add(time.Second)); err != nil || duplicate {
		t.Fatalf("live lease duplicate=%v/%v", duplicate, err)
	}
	recovered, claimed, err := second.ClaimReflection(ctx, userID, "", "", now.Add(time.Minute))
	if err != nil || !claimed || recovered.ID != task.ID {
		t.Fatalf("recover = %+v/%v", recovered, err)
	}
	newMoment := Moment{ID: "second", UserID: userID, MatchID: "match-2", Content: "新比赛", Kind: MomentMatchEvent, Importance: 0.8, LedgerSequence: 43, OccurredAt: now.Add(time.Minute)}
	if err := second.AddReflectionMoment(ctx, newMoment); err != nil {
		t.Fatal(err)
	}
	audit := ReflectionAudit{RunKey: recovered.ID, UserID: userID, MatchID: "match-1", Trigger: "post_match", CitedSequences: []int64{42}, Status: "refreshed", CreatedAt: now}
	if err := second.FinishReflection(ctx, recovered, audit); err != nil {
		t.Fatal(err)
	}
	if err := second.FinishReflection(ctx, recovered, audit); err != nil {
		t.Fatal(err)
	}
	audits, err := second.ReflectionAudits(ctx, userID)
	if err != nil || len(audits) != 1 || !reflect.DeepEqual(audits[0].CitedSequences, []int64{42}) {
		t.Fatalf("audits=%+v/%v", audits, err)
	}
	next, claimed, err := second.ClaimReflection(ctx, userID, "", "idle", now.Add(2*time.Minute))
	if err != nil || !claimed || len(next.Moments) != 1 || next.Moments[0].ID != "second" {
		t.Fatalf("next=%+v/%v", next, err)
	}
}

func TestPostgresReflectionConcurrentBeatFinishesOnce(t *testing.T) {
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		t.Skip("DATABASE_URL not set")
	}
	ctx := context.Background()
	records, err := OpenRecords(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer records.Close()
	userID := fmt.Sprintf("reflection-concurrent-%d", time.Now().UnixNano())
	now := time.Now().UTC()
	if err := records.AddReflectionMoment(ctx, Moment{ID: "concurrent", UserID: userID, MatchID: "match-concurrent", Content: "进球", Kind: MomentMatchEvent, Importance: 0.8, LedgerSequence: 77, OccurredAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := records.EndReflectionMatch(ctx, "match-concurrent", now); err != nil {
		t.Fatal(err)
	}
	defer records.ForgetReflectionUser(context.Background(), userID)
	server := stubQueueServer(&atomic.Int64{})
	defer server.Close()
	var wait sync.WaitGroup
	errors := make(chan error, 2)
	for index := 0; index < 2; index++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			queue := NewQueue(NewMemobase(MemobaseConfig{BaseURL: server.URL, Token: "test-token"}), nil, nil, WithReflectionStore(records))
			_, beatErr := queue.ReflectionBeat(ctx, now)
			errors <- beatErr
		}()
	}
	wait.Wait()
	close(errors)
	for err := range errors {
		if err != nil {
			t.Fatal(err)
		}
	}
	audits, err := records.ReflectionAudits(ctx, userID)
	if err != nil || len(audits) != 1 {
		t.Fatalf("audits=%+v/%v", audits, err)
	}
}

func containsString(values []string, expected string) bool {
	for _, value := range values {
		if value == expected {
			return true
		}
	}
	return false
}
