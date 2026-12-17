package llm

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestEvalMiMoUsesAPIKeyHeader(t *testing.T) {
	var sawAPIKey bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawAPIKey = r.Header.Get("api-key") == "mimo-key" && r.Header.Get("Authorization") == ""
		_ = json.NewEncoder(w).Encode(ChatResponse{
			Choices: []Choice{{Message: Message{Role: "assistant", Content: "我是球球。"}}},
			Usage:   Usage{TotalTokens: 3},
		})
	}))
	defer server.Close()

	client := NewClient(server.URL, "mimo-key", "mimo-v2.5-pro")
	result, err := client.GenerateWithMessages(context.Background(), []Message{{Role: "user", Content: "你是谁？"}}, 0.2)
	if err != nil {
		t.Fatalf("GenerateWithMessages error: %v", err)
	}
	if result.Text != "我是球球。" || !sawAPIKey {
		t.Fatalf("wrong MiMo result/header: result=%+v sawAPIKey=%v", result, sawAPIKey)
	}
}

func TestEvalBearerHeaderForNonMiMoProviders(t *testing.T) {
	var sawBearer bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawBearer = r.Header.Get("Authorization") == "Bearer deepseek-key" && r.Header.Get("api-key") == ""
		_ = json.NewEncoder(w).Encode(ChatResponse{
			Choices: []Choice{{Message: Message{Role: "assistant", Content: "ok"}}},
			Usage:   Usage{TotalTokens: 1},
		})
	}))
	defer server.Close()

	client := NewClient(server.URL, "deepseek-key", "deepseek-v4-flash")
	if _, err := client.Generate(context.Background(), "hi"); err != nil {
		t.Fatalf("Generate error: %v", err)
	}
	if !sawBearer {
		t.Fatalf("expected bearer auth for non-MiMo provider")
	}
}

func TestStreamWithMessagesEmitsTokensUsageAndDone(t *testing.T) {
	var sawStream, sawAccept bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request ChatRequest
		_ = json.NewDecoder(r.Body).Decode(&request)
		sawStream = request.Stream && request.MaxTokens == 80
		sawAccept = r.Header.Get("Accept") == "text/event-stream"
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"行，\"}}]}\n\n")
		flusher.Flush()
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"看着呢。\"}}]}\n\n")
		fmt.Fprint(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":11,\"completion_tokens\":5,\"total_tokens\":16}}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer server.Close()

	client := NewClient(server.URL, "test-key", "test-model")
	var text strings.Builder
	var done Usage
	doneCount := 0
	for chunk := range client.StreamWithMessages(context.Background(), []Message{{Role: "user", Content: "hi"}}, 0.3) {
		if chunk.Err != "" {
			t.Fatalf("stream error: %s", chunk.Err)
		}
		text.WriteString(chunk.Text)
		if chunk.Done {
			doneCount++
			done = Usage{PromptTokens: chunk.PromptTokens, CompletionTokens: chunk.CompletionTokens, TotalTokens: chunk.TotalTokens}
		}
	}
	if !sawStream || !sawAccept {
		t.Fatalf("stream request flags: stream=%v accept=%v", sawStream, sawAccept)
	}
	if text.String() != "行，看着呢。" || doneCount != 1 || done.TotalTokens != 16 || done.PromptTokens != 11 {
		t.Fatalf("stream output text=%q done=%d usage=%+v", text.String(), doneCount, done)
	}
}

func TestStreamWithMessagesReportsEmptyTimeoutAndDisconnectErrors(t *testing.T) {
	cases := []struct {
		name       string
		handler    http.HandlerFunc
		ctxTimeout time.Duration
		wantText   string
		wantErr    string
	}{
		{
			name: "empty stream",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "data: [DONE]\n\n")
			},
			wantErr: "",
		},
		{
			name: "upstream disconnect without done",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"半句\"}}]}\n\n")
			},
			wantText: "半句",
			wantErr:  "llm stream interrupted before completion",
		},
		{
			name: "timeout",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				if flusher, ok := w.(http.Flusher); ok {
					flusher.Flush()
				}
				select {
				case <-r.Context().Done():
				case <-time.After(2 * time.Second):
				}
			},
			ctxTimeout: 40 * time.Millisecond,
			wantErr:    "context deadline exceeded",
		},
		{
			name: "http status error",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte("slow down"))
			},
			wantErr: "llm stream status 429",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			server := httptest.NewServer(testCase.handler)
			defer server.Close()
			client := NewClient(server.URL, "test-key", "test-model")
			ctx := context.Background()
			var cancel context.CancelFunc
			if testCase.ctxTimeout > 0 {
				ctx, cancel = context.WithTimeout(ctx, testCase.ctxTimeout)
				defer cancel()
			}
			var text strings.Builder
			var gotErr string
			for chunk := range client.StreamWithMessages(ctx, []Message{{Role: "user", Content: "hi"}}, 0.3) {
				text.WriteString(chunk.Text)
				if chunk.Err != "" {
					gotErr = chunk.Err
				}
			}
			if text.String() != testCase.wantText {
				t.Fatalf("text = %q, want %q", text.String(), testCase.wantText)
			}
			if testCase.wantErr == "" {
				if gotErr != "" {
					t.Fatalf("unexpected error: %s", gotErr)
				}
			} else if !strings.Contains(gotErr, testCase.wantErr) {
				t.Fatalf("error = %q, want contains %q", gotErr, testCase.wantErr)
			}
		})
	}
}

func TestGenerateWithMessagesLimitUsesRequestedTokenBudget(t *testing.T) {
	var request ChatRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		_ = json.NewEncoder(w).Encode(ChatResponse{
			Choices: []Choice{{Message: Message{Role: "assistant", Content: `{}`}}},
		})
	}))
	defer server.Close()

	client := NewClient(server.URL, "mimo-key", "mimo-v2.5-pro")
	if _, err := client.GenerateWithMessagesLimit(context.Background(), []Message{{Role: "user", Content: "extract"}}, 0.1, 320); err != nil {
		t.Fatalf("GenerateWithMessagesLimit error: %v", err)
	}
	if request.MaxTokens != 320 {
		t.Fatalf("max_tokens = %d, want 320", request.MaxTokens)
	}
}
