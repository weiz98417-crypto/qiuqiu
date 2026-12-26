package memory

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
)

func TestQueueRecallHonorsPortraitEditsAndTombstonesBeforeLimit(t *testing.T) {
	server, requests := stubMemobaseServer(func(r recordedRequest) (int, []byte) {
		switch {
		case r.method == http.MethodGet && strings.HasPrefix(r.path, "/api/v1/users/profile/"):
			// Remote synthesis stays stale even after best-effort sync fails.
			return http.StatusOK, memobaseOK(`{"profiles":[{"id":"team","content":"皇马","attributes":{"topic":"basic_info","sub_topic":"favorite_team"}},{"id":"style","content":"简短直接","attributes":{"topic":"preferences","sub_topic":"reply_style"}}]}`)
		case r.method == http.MethodPut || r.method == http.MethodDelete:
			return http.StatusServiceUnavailable, []byte(`{"errno":1,"errmsg":"unavailable"}`)
		default:
			return http.StatusOK, memobaseOK(`{}`)
		}
	})
	defer server.Close()

	ctx := context.Background()
	overlays := NewMemoryPortraitOverlays()
	queue := NewQueue(NewMemobase(MemobaseConfig{BaseURL: server.URL, Token: "test-token"}), nil, nil, WithPortraitOverlays(overlays), WithRecallDecay(0))
	if _, err := queue.SetPortraitEntry(ctx, "user-1", "basic_info", "favorite_team", "巴萨", "team"); err != nil {
		t.Fatalf("SetPortraitEntry: %v", err)
	}
	recalls := queue.Recall(ctx, Query{UserID: "user-1", Limit: 1})
	if len(recalls) != 1 || recalls[0].Content != "巴萨" {
		t.Fatalf("recalls after local edit = %+v, want the edited team despite failed remote sync", recalls)
	}
	if !strings.HasPrefix(recalls[0].Source, "portrait://local/") {
		t.Fatalf("edited recall source = %q, want local overlay provenance", recalls[0].Source)
	}

	if err := queue.ForgetPortraitEntry(ctx, "user-1", "basic_info", "favorite_team", "team"); err != nil {
		t.Fatalf("ForgetPortraitEntry: %v", err)
	}
	recalls = queue.Recall(ctx, Query{UserID: "user-1", Limit: 1})
	if len(recalls) != 1 || recalls[0].Content != "简短直接" {
		t.Fatalf("recalls after local forget = %+v, want the next valid profile to fill the quota", recalls)
	}
	var putFailed, deleteFailed bool
	for _, request := range requests() {
		putFailed = putFailed || request.method == http.MethodPut
		deleteFailed = deleteFailed || request.method == http.MethodDelete
	}
	if !putFailed || !deleteFailed {
		t.Fatalf("remote mutation requests: PUT=%v DELETE=%v, want both attempted", putFailed, deleteFailed)
	}
}

func TestQueueRecallStopsProfileLegWhenPortraitOverlaysCannotBeRead(t *testing.T) {
	server, _ := stubMemobaseServer(func(r recordedRequest) (int, []byte) {
		if r.method == http.MethodGet && strings.HasPrefix(r.path, "/api/v1/users/profile/") {
			return http.StatusOK, memobaseOK(`{"profiles":[{"content":"已被本地遗忘的旧画像","attributes":{"topic":"basic_info","sub_topic":"favorite_team"}}]}`)
		}
		return http.StatusOK, memobaseOK(`{}`)
	})
	defer server.Close()
	vectorStore := NewMemoryVectorStore()
	if err := vectorStore.Store(context.Background(), Moment{UserID: "user-1", Content: "比赛共同瞬间"}, []float32{1}); err != nil {
		t.Fatalf("Store: %v", err)
	}
	overlays := &failingListOverlays{MemoryPortraitOverlays: *NewMemoryPortraitOverlays(), listErr: errors.New("overlay store unavailable")}
	queue := NewQueue(NewMemobase(MemobaseConfig{BaseURL: server.URL, Token: "test-token"}), nil, nil,
		WithPortraitOverlays(overlays), WithVectorRecall(vectorStore, &stubEmbedder{vector: []float32{1}}), WithRecallDecay(0))
	recalls := queue.Recall(context.Background(), Query{UserID: "user-1", Focus: "比赛", Limit: 3})
	if len(recalls) != 1 || recalls[0].Content != "比赛共同瞬间" {
		t.Fatalf("recalls with unreadable overlays = %+v, want only the independent moment leg", recalls)
	}
}
