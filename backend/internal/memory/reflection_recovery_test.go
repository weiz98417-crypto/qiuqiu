package memory

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type persistedCitationAdapter struct {
	mu        sync.Mutex
	sequences map[string][]int64
}

func (store *persistedCitationAdapter) AppendCitation(_ context.Context, userID string, sequence int64) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	store.sequences[userID] = append(store.sequences[userID], sequence)
	return nil
}

func (store *persistedCitationAdapter) TakeCitations(_ context.Context, userID string) ([]int64, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	sequences := store.sequences[userID]
	delete(store.sequences, userID)
	return sequences, nil
}

func (store *persistedCitationAdapter) ListCitationUsers(_ context.Context) ([]string, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	users := []string{}
	for userID := range store.sequences {
		users = append(users, userID)
	}
	return users, nil
}

func TestReflectionFindsPersistedUsersAfterQueueRestart(t *testing.T) {
	server := stubQueueServer(&atomic.Int64{})
	defer server.Close()
	store := &persistedCitationAdapter{sequences: map[string][]int64{}}
	adapter := NewMemobase(MemobaseConfig{BaseURL: server.URL, Token: "test-token"})
	first := NewQueue(adapter, nil, nil, WithCitationStore(store))
	if err := first.Observe(context.Background(), Moment{UserID: "user-1", Content: "绝杀了", Importance: 0.8, LedgerSequence: 42}); err != nil {
		t.Fatal(err)
	}
	second := NewQueue(adapter, nil, nil, WithCitationStore(store))
	if got := second.ActiveUsers(); !reflect.DeepEqual(got, []string{"user-1"}) {
		t.Fatalf("active users after restart = %v, want [user-1]", got)
	}
}

func TestReflectionBeatRecoversEndedMatchFromLedgerSource(t *testing.T) {
	server := stubQueueServer(&atomic.Int64{})
	defer server.Close()
	store := NewMemoryReflectionStore()
	now := time.Now().UTC()
	queue := NewQueue(NewMemobase(MemobaseConfig{BaseURL: server.URL, Token: "test-token"}), nil, nil,
		WithReflectionStore(store),
		WithReflectionSource(func(context.Context) ([]Moment, error) {
			return []Moment{{ID: "ledger:turn-1", UserID: "user-1", MatchID: "match-1", Kind: MomentMatchEvent, Content: "绝杀了", Importance: 0.8, LedgerSequence: 42, OccurredAt: now.Add(-time.Minute)}}, nil
		}),
		WithReflectionMatchSource(func(context.Context) ([]string, error) { return []string{"match-1"}, nil }))
	results, err := queue.ReflectionBeat(context.Background(), now)
	if err != nil || len(results) != 1 || results[0].Trigger != "post_match" || results[0].MatchID != "match-1" {
		t.Fatalf("post-match results = %+v/%v", results, err)
	}
	audits, err := store.ReflectionAudits(context.Background(), "user-1")
	if err != nil || len(audits) != 1 || !reflect.DeepEqual(audits[0].CitedSequences, []int64{42}) {
		t.Fatalf("reflection audits = %+v/%v", audits, err)
	}
	restarted := NewQueue(queue.adapter, nil, nil, WithReflectionStore(store), WithReflectionMatchSource(func(context.Context) ([]string, error) { return []string{"match-1"}, nil }))
	if repeated, err := restarted.ReflectionBeat(context.Background(), now.Add(2*time.Minute)); err != nil || len(repeated) != 0 {
		t.Fatalf("repeated post-match = %+v/%v, want no duplicate", repeated, err)
	}
}

func TestReflectionBeatKeepsLaterUserLeaseAfterSlowAdapter(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	secondStarted := make(chan struct{})
	releaseSecond := make(chan struct{})
	var profileCalls atomic.Int64
	server, _ := stubMemobaseServer(func(request recordedRequest) (int, []byte) {
		if strings.Contains(request.path, "/users/profile/") {
			switch profileCalls.Add(1) {
			case 1:
				select {
				case <-time.After(40 * time.Millisecond):
				case <-ctx.Done():
				}
			case 2:
				close(secondStarted)
				select {
				case <-releaseSecond:
				case <-ctx.Done():
				}
			}
			return http.StatusOK, memobaseOK(`{"profiles":[]}`)
		}
		return http.StatusOK, memobaseOK(`{}`)
	})
	defer server.Close()
	store := NewMemoryReflectionStore()
	now := time.Now().UTC()
	for _, userID := range []string{"user-1", "user-2"} {
		if err := store.AddReflectionMoment(ctx, Moment{ID: userID, UserID: userID, MatchID: "match-1", Kind: MomentMatchEvent, Content: "绝杀", Importance: 0.8, OccurredAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.EndReflectionMatch(ctx, "match-1", now); err != nil {
		t.Fatal(err)
	}
	queue := NewQueue(NewMemobase(MemobaseConfig{BaseURL: server.URL, Token: "test-token"}), nil, nil, WithReflectionStore(store))
	finished := make(chan error, 1)
	go func() {
		_, err := queue.ReflectionBeat(ctx, now)
		finished <- err
	}()
	select {
	case <-secondStarted:
	case <-ctx.Done():
		t.Fatal("later user's reflection did not reach the adapter")
	}
	_, duplicate, claimErr := store.ClaimReflection(ctx, "user-2", "", "", now.Add(35*time.Second+20*time.Millisecond))
	close(releaseSecond)
	select {
	case err := <-finished:
		if claimErr != nil || duplicate {
			t.Fatalf("later user lease reclaimed during active execution = %v/%v", duplicate, claimErr)
		}
		if err != nil {
			t.Fatalf("reflection beat = %v", err)
		}
	case <-ctx.Done():
		t.Fatal("reflection beat did not finish")
	}
}

func TestReflectionBeatRetriesProfileFailureWithoutReinsertingAcknowledgedMoment(t *testing.T) {
	var failProfile atomic.Bool
	failProfile.Store(true)
	var insertions atomic.Int64
	server, _ := stubMemobaseServer(func(request recordedRequest) (int, []byte) {
		if strings.Contains(request.path, "/blobs/insert/") {
			insertions.Add(1)
		}
		if strings.Contains(request.path, "/users/profile/") && failProfile.Load() {
			return http.StatusServiceUnavailable, []byte(`{}`)
		}
		if strings.Contains(request.path, "/users/profile/") {
			return http.StatusOK, memobaseOK(`{"profiles":[]}`)
		}
		return http.StatusOK, memobaseOK(`{}`)
	})
	defer server.Close()
	store := NewMemoryReflectionStore()
	now := time.Now().UTC()
	moment := Moment{ID: "ledger-42", UserID: "user-1", MatchID: "match-1", Kind: MomentMatchEvent, Content: "绝杀", Importance: 0.8, LedgerSequence: 42, OccurredAt: now}
	queue := NewQueue(NewMemobase(MemobaseConfig{BaseURL: server.URL, Token: "test-token"}), nil, nil,
		WithReflectionStore(store), WithReflectionSource(func(context.Context) ([]Moment, error) { return []Moment{moment}, nil }),
		WithReflectionMatchSource(func(context.Context) ([]string, error) { return []string{"match-1"}, nil }))
	if _, err := queue.ReflectionBeat(context.Background(), now); err == nil {
		t.Fatal("profile failure must remain retryable")
	}
	if audits, _ := store.ReflectionAudits(context.Background(), "user-1"); len(audits) != 0 {
		t.Fatalf("failed beat completed audits=%v", audits)
	}
	failProfile.Store(false)
	restarted := NewQueue(NewMemobase(MemobaseConfig{BaseURL: server.URL, Token: "test-token"}), nil, nil, WithReflectionStore(store))
	results, err := restarted.ReflectionBeat(context.Background(), now.Add(time.Minute))
	if err != nil || len(results) != 1 {
		t.Fatalf("retry=%+v/%v", results, err)
	}
	if insertions.Load() != 1 {
		t.Fatalf("observations=%d, want acknowledged insert only once", insertions.Load())
	}
	audits, err := store.ReflectionAudits(context.Background(), "user-1")
	if err != nil || len(audits) != 1 || !reflect.DeepEqual(audits[0].CitedSequences, []int64{42}) {
		t.Fatalf("retry audits=%+v/%v", audits, err)
	}
}

func TestReflectionBeatReviewTransportFailureRetriesAndRejectionTerminates(t *testing.T) {
	server := stubQueueServer(&atomic.Int64{})
	defer server.Close()
	store := NewMemoryReflectionStore()
	portraits := NewMemoryPortraitOverlays()
	reviewer := &scriptedReviewer{err: errors.New("reviewer offline")}
	now := time.Now().UTC()
	queue := NewQueue(NewMemobase(MemobaseConfig{BaseURL: server.URL, Token: "test-token"}), nil, nil,
		WithReflectionStore(store), WithPortraitOverlays(portraits), WithWritebackReviewer(reviewer),
		WithReflectionSource(func(context.Context) ([]Moment, error) {
			return []Moment{{ID: "preference-1", UserID: "user-1", Kind: MomentUserFact, Content: "我支持皇马", Importance: 0.9, MatchID: "match-1", OccurredAt: now}}, nil
		}),
		WithReflectionMatchSource(func(context.Context) ([]string, error) { return []string{"match-1"}, nil }))
	if _, err := queue.ReflectionBeat(context.Background(), now); err == nil {
		t.Fatal("review transport failure must not land claim")
	}
	if entries, err := portraits.CurrentPortrait(context.Background(), "user-1"); err != nil || len(entries) != 0 {
		t.Fatalf("profile after failure=%+v/%v", entries, err)
	}
	reviewer.err = nil
	reviewer.verdict = WritebackVerdict{OK: false, Reason: "不适合画像"}
	results, err := queue.ReflectionBeat(context.Background(), now.Add(time.Minute))
	if err != nil || len(results) != 1 || results[0].Status != "review_rejected" {
		t.Fatalf("rejection result=%+v/%v", results, err)
	}
	if repeated, err := queue.ReflectionBeat(context.Background(), now.Add(2*time.Minute)); err != nil || len(repeated) != 0 {
		t.Fatalf("terminal rejection retried=%+v/%v", repeated, err)
	}
}
