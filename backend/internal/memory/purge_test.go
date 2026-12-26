package memory

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"qiuqiu/internal/privacy"
)

func TestDropUserMemoryStopsQueuedMaterialAndReadAdapters(t *testing.T) {
	server := stubQueueServer(&atomic.Int64{})
	defer server.Close()
	store := NewMemoryReflectionStore()
	queue := NewQueue(NewMemobase(MemobaseConfig{BaseURL: server.URL, Token: "test-token"}), nil, nil, WithReflectionStore(store))
	if err := queue.Observe(context.Background(), Moment{ID: "old-user-material", UserID: "deleted", MatchID: "match-1", Kind: MomentUserFact, Content: "我支持皇马", Importance: 0.9}); err != nil {
		t.Fatal(err)
	}
	if err := queue.DropUserMemory(context.Background(), "deleted"); err != nil {
		t.Fatal(err)
	}
	queue.NotifyMatchEnded("match-1")
	if results, err := queue.ReflectionBeat(context.Background(), time.Now().UTC()); err != nil || len(results) != 0 {
		t.Fatalf("deleted beat=%+v/%v", results, err)
	}
	if _, err := queue.Portrait(context.Background(), "deleted"); !errors.Is(err, privacy.ErrDataDeleted) {
		t.Fatalf("portrait error=%v", err)
	}
	if recalls := queue.Recall(context.Background(), Query{UserID: "deleted"}); len(recalls) != 0 {
		t.Fatalf("deleted recalls=%v", recalls)
	}
	users, err := store.ReflectionUsers(context.Background())
	if err != nil || containsString(users, "deleted") {
		t.Fatalf("deleted reappeared=%v/%v", users, err)
	}
}

func TestFakePurgeUserRemovesOnlyTheirMemory(t *testing.T) {
	fake := NewFake()
	ctx := context.Background()
	for _, userID := range []string{"deleted", "retained"} {
		if err := fake.Observe(ctx, Moment{UserID: userID, Kind: MomentUserFact, Content: "我支持皇马", Importance: 0.8}); err != nil {
			t.Fatal(err)
		}
		if _, err := fake.AppendThread(ctx, Thread{UserID: userID, Kind: ThreadPromise, Content: "明天继续看"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := fake.PurgeUser(ctx, "deleted"); err != nil {
		t.Fatal(err)
	}
	if recalls := fake.Recall(ctx, Query{UserID: "deleted"}); len(recalls) != 0 {
		t.Fatalf("deleted recalls=%v", recalls)
	}
	if threads, err := fake.Threads(ctx, "deleted"); err != nil || len(threads) != 0 {
		t.Fatalf("deleted threads=%v/%v", threads, err)
	}
	if recalls := fake.Recall(ctx, Query{UserID: "retained"}); len(recalls) != 1 {
		t.Fatalf("retained recalls=%v", recalls)
	}
}
