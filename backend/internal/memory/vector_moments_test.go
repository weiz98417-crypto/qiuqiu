package memory

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestMemoryVectorMomentsKeepMatchAttributionAndUserOwnership(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryVectorStore()
	now := time.Now().UTC()
	for _, moment := range []Moment{
		{UserID: "user-1", MatchID: "match-old", Content: "旧比赛", OccurredAt: now.Add(-time.Hour)},
		{UserID: "user-2", MatchID: "match-other", Content: "另一位用户", OccurredAt: now.Add(time.Hour)},
		{UserID: "user-1", MatchID: "match-new", Content: "新比赛", OccurredAt: now},
	} {
		if err := store.Store(ctx, moment, []float32{1}); err != nil {
			t.Fatal(err)
		}
	}
	moments, err := store.ListMoments(ctx, "user-1", 1, 0)
	if err != nil || len(moments) != 1 || moments[0].MatchID != "match-new" || moments[0].ID == "" {
		t.Fatalf("newest moment = %+v/%v", moments, err)
	}
	newID := moments[0].ID
	if err := store.ForgetMoment(ctx, "user-2", newID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-user forget = %v", err)
	}
	older, err := store.ListMoments(ctx, "user-1", 1, 1)
	if err != nil || len(older) != 1 || older[0].MatchID != "match-old" || older[0].ID == newID {
		t.Fatalf("older page = %+v/%v", older, err)
	}
	if err := store.ForgetMoment(ctx, "user-1", newID); err != nil {
		t.Fatal(err)
	}
	moments, err = store.ListMoments(ctx, "user-1", 20, 0)
	if err != nil || len(moments) != 1 || moments[0].MatchID != "match-old" {
		t.Fatalf("moments after forget = %+v/%v", moments, err)
	}
}
