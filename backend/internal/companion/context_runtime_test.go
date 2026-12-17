package companion

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"qiuqiu/internal/llm"
	"qiuqiu/internal/matchstate"
	"qiuqiu/internal/relationship"
)

func TestAgentRecordsPromptContextSnapshotAndModelUsage(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(llm.ChatResponse{
			Choices: []llm.Choice{{Message: llm.Message{Role: "assistant", Content: "行，陪你看着。"}}},
			Usage:   llm.Usage{PromptTokens: 120, CompletionTokens: 12, TotalTokens: 132},
		})
	}))
	defer server.Close()

	realizer := NewLLMReplyRealizer(llm.NewClient(server.URL, "test-key", "test-model")).
		WithSystemPrompt("你是球球的语言实现层。").
		WithPromptProvenance("v1.0", "prompt-hash-123", "bundle")
	agent := NewAgent(NewStoreMemoryTools(matchstate.NewStore())).
		WithDirector(relationship.NewDirector(relationship.NewMemoryRepository())).
		WithRealizer(realizer, time.Second)
	response, err := agent.HandleMessage(context.Background(), MessageRequest{
		SignalID: "runtime-trace-1", MatchID: "match-1", UserID: "user-1",
		Text: "陪我看会儿吧", Now: time.Date(2026, 12, 1, 20, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("HandleMessage: %v", err)
	}
	if response.Trace.PromptVersion != "v1.0" || response.Trace.PromptHash != "prompt-hash-123" || response.Trace.PromptSource != "bundle" {
		t.Fatalf("prompt provenance missing: %+v", response.Trace)
	}
	if response.Trace.ContextSnapshot == nil || response.Trace.ContextSnapshot.PromptBundle.Version != "v1.0" {
		t.Fatalf("context snapshot missing: %+v", response.Trace.ContextSnapshot)
	}
	if len(response.Trace.ModelCalls) != 1 {
		t.Fatalf("model calls = %+v", response.Trace.ModelCalls)
	}
	call := response.Trace.ModelCalls[0]
	if call.Role != "realizer" || call.Model != "test-model" || call.PromptTokens != 120 || call.CompletionTokens != 12 || call.TotalTokens != 132 || call.UsageMissing {
		t.Fatalf("unexpected model call trace: %+v", call)
	}
	// Ensure the snapshot reports protected blocks and a deterministic hash.
	if response.Trace.ContextSnapshot.Hash == "" || len(response.Trace.ContextSnapshot.Blocks) == 0 {
		t.Fatalf("snapshot summary incomplete: %+v", response.Trace.ContextSnapshot)
	}
}
