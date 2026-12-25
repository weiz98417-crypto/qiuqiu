package memory

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"qiuqiu/internal/matchstate"
)

func TestPostgresVectorMomentsKeepMatchAttributionAcrossRestart(t *testing.T) {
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
	store, err := OpenPostgresVectorStore(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	userID := fmt.Sprintf("moment-attribution-%d", time.Now().UnixNano())
	vector := make([]float32, 1024)
	vector[0] = 1
	if err := store.Store(ctx, Moment{UserID: userID, MatchID: "watched-match", Kind: MomentMatchEvent, Content: "这场绝杀", Importance: 0.8, OccurredAt: time.Now().UTC()}, vector); err != nil {
		store.Close()
		t.Fatal(err)
	}
	otherVector := make([]float32, 1024)
	otherVector[1] = 1
	if err := store.Store(ctx, Moment{UserID: userID, MatchID: "other-match", Content: "另一场比赛", OccurredAt: time.Now().UTC().Add(time.Minute)}, otherVector); err != nil {
		store.Close()
		t.Fatal(err)
	}
	store.Close()
	reopened, err := OpenPostgresVectorStore(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	defer reopened.pool.Exec(context.Background(), "DELETE FROM embedding_moments WHERE user_id=$1", userID)
	moments, err := reopened.ListMoments(ctx, userID, 20, 0)
	if err != nil || len(moments) != 2 || moments[1].MatchID != "watched-match" || moments[1].Kind != MomentMatchEvent {
		t.Fatalf("reopened moments = %+v/%v", moments, err)
	}
	matched, err := reopened.ListMomentsForMatch(ctx, userID, "watched-match", 1)
	if err != nil || len(matched) != 1 || matched[0].Content != "这场绝杀" {
		t.Fatalf("matched moments = %+v/%v", matched, err)
	}
	recalls, err := reopened.Search(ctx, userID, vector, 1)
	if err != nil || len(recalls) != 1 || recalls[0].Content != "这场绝杀" || recalls[0].Score < 0.99 {
		t.Fatalf("vector recall = %+v/%v", recalls, err)
	}
	content, err := reopened.SearchByContent(ctx, userID, "绝杀", 1)
	if err != nil || len(content) != 1 || content[0].Content != "这场绝杀" {
		t.Fatalf("content recall = %+v/%v", content, err)
	}
}
