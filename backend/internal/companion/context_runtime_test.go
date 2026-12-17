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
	"qiuqiu/internal/modelgateway"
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

func TestAgentRealizerThroughModelGatewayRecordsUsageAndFailureFallback(t *testing.T) {
	successServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request llm.ChatRequest
		_ = json.NewDecoder(r.Body).Decode(&request)
		if request.Model != "realizer-model" {
			t.Errorf("request model = %q, want realizer-model", request.Model)
		}
		_ = json.NewEncoder(w).Encode(llm.ChatResponse{
			Choices: []llm.Choice{{Message: llm.Message{Role: "assistant", Content: "行，陪你看着。"}}},
			Usage:   llm.Usage{PromptTokens: 30, CompletionTokens: 6, TotalTokens: 36},
		})
	}))
	defer successServer.Close()
	gateway := modelgateway.New(llm.NewClient(successServer.URL, "test-key", "default-model"), "default-model", "realizer-model")
	agent := NewAgent(NewStoreMemoryTools(matchstate.NewStore())).
		WithDirector(relationship.NewDirector(relationship.NewMemoryRepository())).
		WithRealizer(NewLLMReplyRealizer(gateway.Client(modelgateway.RoleRealizer)), time.Second)
	response, err := agent.HandleMessage(context.Background(), MessageRequest{
		SignalID: "gateway-success-1", MatchID: "match-1", UserID: "user-1", Text: "在吗",
		Now: time.Date(2026, 12, 17, 20, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("HandleMessage: %v", err)
	}
	if response.Reply != "行，陪你看着。" || len(response.Trace.ModelCalls) != 1 {
		t.Fatalf("reply=%q modelCalls=%+v", response.Reply, response.Trace.ModelCalls)
	}
	call := response.Trace.ModelCalls[0]
	if call.Role != "realizer" || call.Model != "realizer-model" || call.TotalTokens != 36 || call.UsageMissing || call.LatencyMS < 0 {
		t.Fatalf("model call trace = %+v", call)
	}
	record, ok := gateway.LastRecord()
	if !ok || record.Role != "realizer" || record.Model != "realizer-model" || record.TotalTokens != 36 || record.LatencyMS < 0 || record.Error != "" {
		t.Fatalf("gateway record = %+v ok=%v", record, ok)
	}

	failServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("upstream down"))
	}))
	defer failServer.Close()
	failGateway := modelgateway.New(llm.NewClient(failServer.URL, "test-key", "default-model"), "default-model", "realizer-model")
	failAgent := NewAgent(NewStoreMemoryTools(matchstate.NewStore())).
		WithDirector(relationship.NewDirector(relationship.NewMemoryRepository())).
		WithRealizer(NewLLMReplyRealizer(failGateway.Client(modelgateway.RoleRealizer)), time.Second)
	failed, err := failAgent.HandleMessage(context.Background(), MessageRequest{
		SignalID: "gateway-fail-1", MatchID: "match-1", UserID: "user-1", Text: "在吗",
		Now: time.Date(2026, 12, 17, 20, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatalf("failed HandleMessage should fall back to text: %v", err)
	}
	if failed.Reply == "" || failed.Trace.Reason != "realize_fallback_error" || len(failed.Trace.ModelCalls) != 1 || failed.Trace.ModelCalls[0].Error == "" {
		t.Fatalf("failure fallback = %q reason=%q calls=%+v", failed.Reply, failed.Trace.Reason, failed.Trace.ModelCalls)
	}
	failRecord, ok := failGateway.LastRecord()
	if !ok || failRecord.Role != "realizer" || failRecord.Model != "realizer-model" || failRecord.Error == "" || failRecord.Fallback == "" || failRecord.LatencyMS < 0 {
		t.Fatalf("gateway failure record = %+v ok=%v", failRecord, ok)
	}
}
