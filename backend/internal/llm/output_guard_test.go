package llm

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestToolCallTextFilterChunkBoundarySafe(t *testing.T) {
	f := NewToolCallTextFilter()
	chunks := []string{"这场球真刺激！<to", "ol_call><function=get_score>", "</tool_call> 皇马逆转了。", "<tool_call>未闭合残块"}
	var got string
	for _, ch := range chunks {
		got += f.Feed(ch)
	}
	got += f.Flush()
	want := "这场球真刺激！ 皇马逆转了。"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestWebSearchHotToggle(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"最新转会消息<tool_call>drop</tool_call>已官宣。"}}]}`))
	}))
	defer srv.Close()

	ws := NewWebSearchClient(srv.URL, "k", "mimo-v2.6-flash", false)
	if ws.Enabled() {
		t.Fatal("expected disabled initially")
	}
	if _, err := ws.Search(context.Background(), "转会"); err == nil {
		t.Fatal("expected error when disabled")
	}
	ws.SetEnabled(true)
	got, err := ws.Search(context.Background(), "转会")
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if got != "最新转会消息已官宣。" {
		t.Fatalf("got %q", got)
	}
}
