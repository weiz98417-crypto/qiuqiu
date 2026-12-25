package memory

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestReflectionBeatDecaysStalePortraitAfterRenewingClaimsAndSurvivesRetry(t *testing.T) {
	var failProfile atomic.Bool
	failProfile.Store(true)
	var insertions atomic.Int64
	server, _ := stubMemobaseServer(func(request recordedRequest) (int, []byte) {
		if strings.Contains(request.path, "/blobs/insert/") {
			insertions.Add(1)
		}
		if strings.Contains(request.path, "/users/profile/") {
			if failProfile.Load() {
				return http.StatusServiceUnavailable, []byte(`{}`)
			}
			return http.StatusOK, memobaseOK(`{"profiles":[]}`)
		}
		return http.StatusOK, memobaseOK(`{}`)
	})
	defer server.Close()
	ctx := context.Background()
	base := time.Date(2026, 7, 10, 20, 0, 0, 0, time.UTC)
	now := base
	portraits := NewMemoryPortraitOverlays().WithClock(func() time.Time { return now })
	for _, entry := range []PortraitClaim{
		{Topic: PortraitClaimTopic, SubTopic: PortraitClaimSubTopic, Content: "我支持巴萨"},
		{Topic: "preferences", SubTopic: "watching_style", Content: "喜欢热闹"},
	} {
		if _, err := portraits.Put(ctx, "user-1", entry.Topic, entry.SubTopic, entry.Content); err != nil {
			t.Fatal(err)
		}
	}
	if err := portraits.Delete(ctx, "user-1", "preferences", "forgotten"); err != nil {
		t.Fatal(err)
	}
	now = base.Add(95 * 24 * time.Hour)
	store := NewMemoryReflectionStore()
	moment := Moment{ID: "new-preference", UserID: "user-1", Kind: MomentUserFact, Content: "我现在支持皇马", Importance: 0.9, MatchID: "match-1", OccurredAt: now}
	if err := store.AddReflectionMoment(ctx, moment); err != nil {
		t.Fatal(err)
	}
	if err := store.EndReflectionMatch(ctx, "match-1", now); err != nil {
		t.Fatal(err)
	}
	audit := &auditLog{}
	newQueue := func() *Queue {
		return NewQueue(NewMemobase(MemobaseConfig{BaseURL: server.URL, Token: "test-token"}), audit, nil,
			WithReflectionStore(store), WithPortraitOverlays(portraits), WithPortraitDecay(90))
	}
	if _, err := newQueue().ReflectionBeat(ctx, now); err == nil {
		t.Fatal("profile failure must leave the reflection retryable")
	}
	failProfile.Store(false)
	results, err := newQueue().ReflectionBeat(ctx, now.Add(time.Minute))
	if err != nil || len(results) != 1 || results[0].Status != "refreshed" {
		t.Fatalf("retry results=%+v/%v", results, err)
	}
	if insertions.Load() != 1 {
		t.Fatalf("observations=%d, want one acknowledged insertion across retry", insertions.Load())
	}
	current, err := portraits.CurrentPortrait(ctx, "user-1")
	if err != nil {
		t.Fatal(err)
	}
	seenRenewed, seenTombstone := false, false
	for _, entry := range current {
		switch entry.SubTopic {
		case PortraitClaimSubTopic:
			seenRenewed = entry.Content == moment.Content && entry.ValidFrom.Equal(now)
		case "forgotten":
			seenTombstone = entry.Deleted
		case "watching_style":
			t.Fatalf("stale portrait entry survived the active reflection path: %+v", entry)
		}
	}
	if !seenRenewed || !seenTombstone {
		t.Fatalf("renewed claim or deletion mask lost: %+v", current)
	}
	if audit.count("portrait_decay_applied") != 1 {
		t.Fatalf("decay audit count=%d, want one despite retry", audit.count("portrait_decay_applied"))
	}
}

type failingReflectionDecayStore struct {
	*MemoryPortraitOverlays
	calls int
}

func (store *failingReflectionDecayStore) DecayBefore(context.Context, string, int) (int, error) {
	store.calls++
	return 0, errors.New("decay store unavailable")
}

func TestReflectionBeatPortraitDecayFailureIsAuditedWithoutFailingTask(t *testing.T) {
	server := stubQueueServer(&atomic.Int64{})
	defer server.Close()
	ctx := context.Background()
	now := time.Now().UTC()
	store := NewMemoryReflectionStore()
	if err := store.AddReflectionMoment(ctx, Moment{ID: "event-1", UserID: "user-1", Kind: MomentMatchEvent, Content: "绝杀", Importance: 0.8, MatchID: "match-1", OccurredAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := store.EndReflectionMatch(ctx, "match-1", now); err != nil {
		t.Fatal(err)
	}
	portraits := &failingReflectionDecayStore{MemoryPortraitOverlays: NewMemoryPortraitOverlays()}
	audit := &auditLog{}
	queue := NewQueue(NewMemobase(MemobaseConfig{BaseURL: server.URL, Token: "test-token"}), audit, nil,
		WithReflectionStore(store), WithPortraitOverlays(portraits), WithPortraitDecay(90))
	results, err := queue.ReflectionBeat(ctx, now)
	if err != nil || len(results) != 1 || results[0].Status != "refreshed" {
		t.Fatalf("reflection failed on best-effort decay: %+v/%v", results, err)
	}
	if portraits.calls != 1 || audit.count("portrait_decay_skipped") != 1 {
		t.Fatalf("decay attempts=%d skipped audits=%d, want one each", portraits.calls, audit.count("portrait_decay_skipped"))
	}
}
