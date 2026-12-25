package memory

import (
	"context"
	"testing"
	"time"
)

func TestMemoryReflectionClaimKeepsNewMaterialForNextBeat(t *testing.T) {
	store := NewMemoryReflectionStore()
	first := Moment{ID: "m-1", UserID: "user-1", Kind: MomentUserFact, Content: "我支持皇马", Importance: 0.9, LedgerSequence: 10, OccurredAt: time.Now().Add(-time.Hour)}
	second := Moment{ID: "m-2", UserID: "user-1", Kind: MomentUserFact, Content: "我也看女足", Importance: 0.9, LedgerSequence: 11, OccurredAt: time.Now()}
	if err := store.AddReflectionMoment(context.Background(), first); err != nil {
		t.Fatal(err)
	}
	task, claimed, err := store.ClaimReflection(context.Background(), "user-1", "", "idle", time.Now())
	if err != nil || !claimed {
		t.Fatalf("claim = %v/%v", task, err)
	}
	if err := store.AddReflectionMoment(context.Background(), second); err != nil {
		t.Fatal(err)
	}
	if err := store.FinishReflection(context.Background(), task, ReflectionAudit{RunKey: task.ID, UserID: task.UserID, Status: "refreshed"}); err != nil {
		t.Fatal(err)
	}
	next, claimed, err := store.ClaimReflection(context.Background(), "user-1", "", "idle", time.Now().Add(time.Hour))
	if err != nil || !claimed {
		t.Fatalf("next claim = %v/%v", next, err)
	}
	if len(next.Moments) != 1 || next.Moments[0].ID != "m-2" {
		t.Fatalf("next moments = %+v, want only m-2", next.Moments)
	}
}

func TestMemoryReflectionRetryPreservesTask(t *testing.T) {
	store := NewMemoryReflectionStore()
	moment := Moment{ID: "m-1", UserID: "user-1", Content: "重要", Importance: 0.9, OccurredAt: time.Now().Add(-time.Hour)}
	_ = store.AddReflectionMoment(context.Background(), moment)
	task, claimed, err := store.ClaimReflection(context.Background(), "user-1", "", "idle", time.Now())
	if err != nil || !claimed {
		t.Fatalf("claim = %v/%v", task, err)
	}
	if err := store.RetryReflection(context.Background(), task, "transport", time.Now().Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	retry, claimed, err := store.ClaimReflection(context.Background(), "user-1", "", "idle", time.Now())
	if err != nil || !claimed || retry.ID != task.ID || retry.Attempts != task.Attempts+1 {
		t.Fatalf("retry = %+v/%v", retry, err)
	}
}
