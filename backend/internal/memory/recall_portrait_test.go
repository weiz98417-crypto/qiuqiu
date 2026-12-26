package memory

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
)

func TestQueueRecallHonorsPortraitEditsAndForgetsWhenRemoteSyncFails(t *testing.T) {
	server, _ := stubMemobaseServer(func(request recordedRequest) (int, []byte) {
		switch {
		case request.method == http.MethodPut || request.method == http.MethodDelete:
			return http.StatusInternalServerError, []byte("remote mutation unavailable")
		case strings.HasPrefix(request.path, "/api/v1/users/profile/"):
			return http.StatusOK, memobaseOK(`{"profiles":[{"id":"team","content":"皇马","attributes":{"topic":"basic_info","sub_topic":"favorite_team"}},{"id":"player","content":"佩德里","attributes":{"topic":"basic_info","sub_topic":"favorite_player"}}]}`)
		default:
			return http.StatusOK, memobaseOK(`{}`)
		}
	})
	defer server.Close()
	ctx := context.Background()
	queue := NewQueue(NewMemobase(MemobaseConfig{BaseURL: server.URL, Token: "test-token"}), nil, nil, WithPortraitOverlays(NewMemoryPortraitOverlays()))
	if _, err := queue.SetPortraitEntry(ctx, "user-1", "basic_info", "favorite_team", "巴萨", "team"); err != nil {
		t.Fatal(err)
	}
	if err := queue.ForgetPortraitEntry(ctx, "user-1", "basic_info", "favorite_player", "player"); err != nil {
		t.Fatal(err)
	}
	recalls := queue.Recall(ctx, Query{UserID: "user-1", Focus: "皇马"})
	if len(recalls) != 1 || recalls[0].Content != "巴萨" || recalls[0].Source != "portrait://local/basic_info/favorite_team" {
		t.Fatalf("recalls after failed remote mutations = %+v", recalls)
	}
	block := RenderRecallBlock(recalls)
	if strings.Contains(block, "皇马") || strings.Contains(block, "佩德里") {
		t.Fatalf("stale portrait leaked through recall: %q", block)
	}
}

func TestQueueRecallUsesLocalPortraitWhenMemobaseIsUnconfigured(t *testing.T) {
	ctx := context.Background()
	queue := NewQueue(NewMemobase(MemobaseConfig{}), nil, nil, WithPortraitOverlays(NewMemoryPortraitOverlays()))
	if _, err := queue.SetPortraitEntry(ctx, "user-1", "preferences", "reply_style", "简短直接", ""); err != nil {
		t.Fatal(err)
	}
	if recalls := queue.Recall(ctx, Query{UserID: "user-1"}); len(recalls) != 1 || recalls[0].Content != "简短直接" {
		t.Fatalf("local portrait recall = %+v", recalls)
	}
	if recalls := queue.Recall(ctx, Query{UserID: "user-2"}); len(recalls) != 0 {
		t.Fatalf("cross-user local recall = %+v", recalls)
	}
}

func TestQueueRecallAbstainsWhenPortraitAuthorityCannotBeRead(t *testing.T) {
	server, _ := stubMemobaseServer(func(request recordedRequest) (int, []byte) {
		if strings.HasPrefix(request.path, "/api/v1/users/profile/") {
			return http.StatusOK, memobaseOK(`{"profiles":[{"content":"皇马","attributes":{"topic":"basic_info","sub_topic":"favorite_team"}}]}`)
		}
		return http.StatusOK, memobaseOK(`{}`)
	})
	defer server.Close()
	overlays := &failingListOverlays{MemoryPortraitOverlays: *NewMemoryPortraitOverlays(), listErr: errors.New("authority unavailable")}
	queue := NewQueue(NewMemobase(MemobaseConfig{BaseURL: server.URL, Token: "test-token"}), nil, nil, WithPortraitOverlays(overlays))
	if recalls := queue.Recall(context.Background(), Query{UserID: "user-1", Focus: "皇马"}); len(recalls) != 0 {
		t.Fatalf("unverified remote portrait recalled: %+v", recalls)
	}
}
