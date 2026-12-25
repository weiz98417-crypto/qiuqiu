package main

import (
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"

	"qiuqiu/internal/journal"
	"qiuqiu/internal/memory"
)

type albumTestEmbedder struct{}

func (albumTestEmbedder) Embed(context.Context, string) ([]float32, error) {
	return []float32{1}, nil
}

func TestJournalAlbumKeepsOlderMatchMomentsAndUserOwnership(t *testing.T) {
	ctx := context.Background()
	store := memory.NewMemoryVectorStore()
	now := time.Now().UTC()
	moments := []memory.Moment{
		{UserID: "user-1", MatchID: "old-match", Content: "那场绝杀", OccurredAt: now.Add(-time.Hour)},
		{UserID: "user-2", MatchID: "old-match", Content: "另一位用户的瞬间", OccurredAt: now},
		{UserID: "user-1", Content: "未归属旧素材", OccurredAt: now},
	}
	for index := range 105 {
		moments = append(moments, memory.Moment{UserID: "user-1", MatchID: "new-match", Content: fmt.Sprintf("近期瞬间 %d", index), OccurredAt: now.Add(time.Duration(index) * time.Second)})
	}
	for _, moment := range moments {
		if err := store.Store(ctx, moment, []float32{1}); err != nil {
			t.Fatal(err)
		}
	}
	queue := memory.NewQueue(memory.NewMemobase(memory.MemobaseConfig{}), nil, nil, memory.WithVectorRecall(store, albumTestEmbedder{}))
	journals := &journal.MemoryStore{}
	if err := journals.Put(ctx, journal.Entry{ID: "old-journal", UserID: "user-1", MatchID: "old-match", Season: "2026", Body: "比赛结束了。", CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	album, err := journal.BuildAlbum(ctx, journals, newQueueMomentSource(queue), "user-1", "2026")
	if err != nil || len(album) != 1 || !reflect.DeepEqual(album[0].Moments, []string{"那场绝杀"}) {
		t.Fatalf("album = %+v/%v", album, err)
	}
	old, err := queue.ListMomentsForMatch(ctx, "user-1", "old-match", 100)
	if err != nil || len(old) != 1 {
		t.Fatalf("old moments = %+v/%v", old, err)
	}
	if err := queue.ForgetMoment(ctx, "user-1", old[0].ID); err != nil {
		t.Fatal(err)
	}
	album, err = journal.BuildAlbum(ctx, journals, newQueueMomentSource(queue), "user-1", "2026")
	if err != nil || len(album) != 1 || len(album[0].Moments) != 0 {
		t.Fatalf("album after forgetting moment = %+v/%v", album, err)
	}
}
