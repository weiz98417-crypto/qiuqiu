package modelgateway

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"qiuqiu/internal/llm"
)

func TestGatewayRoutesRoleModelsAndRecordsUsage(t *testing.T) {
	var models []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request llm.ChatRequest
		_ = json.NewDecoder(r.Body).Decode(&request)
		models = append(models, request.Model)
		_ = json.NewEncoder(w).Encode(llm.ChatResponse{
			Choices: []llm.Choice{{Message: llm.Message{Role: "assistant", Content: "好。"}}},
			Usage:   llm.Usage{PromptTokens: 7, CompletionTokens: 2, TotalTokens: 9},
		})
	}))
	defer server.Close()

	base := llm.NewClient(server.URL, "key", "default-model")
	gateway := New(base, "default-model", "realizer-model")
	realizer := gateway.Client(RoleRealizer)
	defaultClient := gateway.Client(RoleDefault)

	if realizer.ModelName() != "realizer-model" || defaultClient.ModelName() != "default-model" {
		t.Fatalf("role models: realizer=%q default=%q", realizer.ModelName(), defaultClient.ModelName())
	}
	result, err := realizer.GenerateWithMessages(context.Background(), []llm.Message{{Role: "user", Content: "hi"}}, 0.5)
	if err != nil || result.Text != "好。" {
		t.Fatalf("generate: result=%+v err=%v", result, err)
	}
	if _, err := defaultClient.GenerateWithMessages(context.Background(), []llm.Message{{Role: "user", Content: "hi"}}, 0.5); err != nil {
		t.Fatalf("default generate: %v", err)
	}
	if len(models) != 2 || models[0] != "realizer-model" || models[1] != "default-model" {
		t.Fatalf("request models = %v", models)
	}
	records := gateway.Records()
	if len(records) != 2 {
		t.Fatalf("records = %+v", records)
	}
	first := records[0]
	if first.Role != RoleRealizer || first.Model != "realizer-model" || first.Operation != "generate" || first.PromptTokens != 7 || first.CompletionTokens != 2 || first.TotalTokens != 9 || first.UsageMissing || first.Error != "" || first.LatencyMS < 0 {
		t.Fatalf("first record = %+v", first)
	}
	last, ok := gateway.LastRecord()
	if !ok || last.Role != RoleDefault {
		t.Fatalf("last record = %+v ok=%v", last, ok)
	}
}

func TestGatewayEmptyRealizerModelFallsBackToDefault(t *testing.T) {
	base := llm.NewClient("http://example.invalid", "key", "base-model")
	gateway := New(base, "default-model", "")
	if got := gateway.ModelForRole(RoleRealizer); got != "default-model" {
		t.Fatalf("realizer model = %q, want default fallback", got)
	}
	gateway = New(base, "", "")
	if got := gateway.ModelForRole(RoleDefault); got != "base-model" {
		t.Fatalf("empty config model = %q, want base model", got)
	}
}

func TestGatewayMarksMissingUsageWithoutFabricatingTokens(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(llm.ChatResponse{
			Choices: []llm.Choice{{Message: llm.Message{Role: "assistant", Content: "好。"}}},
		})
	}))
	defer server.Close()
	gateway := New(llm.NewClient(server.URL, "key", "model"), "model", "")
	if _, err := gateway.Client(RoleRealizer).GenerateWithMessages(context.Background(), []llm.Message{{Role: "user", Content: "hi"}}, 0.5); err != nil {
		t.Fatalf("generate: %v", err)
	}
	record, _ := gateway.LastRecord()
	if !record.UsageMissing || record.TotalTokens != 0 || record.PromptTokens != 0 || record.CompletionTokens != 0 {
		t.Fatalf("usage missing record = %+v", record)
	}
}

func TestGatewayRecordsUpstreamErrorsTimeoutsAndBreakerOpen(t *testing.T) {
	t.Run("5xx error", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte("slow down"))
		}))
		defer server.Close()
		gateway := New(llm.NewClient(server.URL, "key", "model"), "model", "")
		if _, err := gateway.Client(RoleRealizer).GenerateWithMessages(context.Background(), []llm.Message{{Role: "user", Content: "hi"}}, 0.5); err == nil {
			t.Fatal("expected 429 error")
		}
		record, _ := gateway.LastRecord()
		if !strings.Contains(record.Error, "llm status 429") || record.Fallback == "" {
			t.Fatalf("error record = %+v", record)
		}
	})
	t.Run("context timeout", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
			case <-time.After(2 * time.Second):
			}
		}))
		defer server.Close()
		gateway := New(llm.NewClient(server.URL, "key", "model"), "model", "")
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
		defer cancel()
		if _, err := gateway.Client(RoleRealizer).GenerateWithMessages(ctx, []llm.Message{{Role: "user", Content: "hi"}}, 0.5); err == nil {
			t.Fatal("expected timeout error")
		}
		record, _ := gateway.LastRecord()
		if record.Error == "" || record.Fallback != "timeout" {
			t.Fatalf("timeout record = %+v", record)
		}
	})
	t.Run("circuit opens after three failures", func(t *testing.T) {
		var requests atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests.Add(1)
			w.WriteHeader(http.StatusInternalServerError)
		}))
		defer server.Close()
		gateway := New(llm.NewClient(server.URL, "key", "model"), "model", "")
		client := gateway.Client(RoleRealizer)
		for index := 0; index < 4; index++ {
			_, _ = client.GenerateWithMessages(context.Background(), []llm.Message{{Role: "user", Content: "hi"}}, 0.5)
		}
		record, _ := gateway.LastRecord()
		if requests.Load() != 3 || !strings.Contains(record.Error, "llm unavailable") || record.Fallback != "circuit_open" {
			t.Fatalf("requests=%d last record=%+v", requests.Load(), record)
		}
		if client.CircuitState() != "open" {
			t.Fatalf("circuit state = %q", client.CircuitState())
		}
	})
}

func TestGatewayStreamsTokensAndRecordsUsage(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"行\"}}]}\n\n")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"，看着。\"}}]}\n\n")
		fmt.Fprint(w, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":3,\"completion_tokens\":4,\"total_tokens\":7}}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer server.Close()
	gateway := New(llm.NewClient(server.URL, "key", "model"), "default-model", "realizer-model")
	var text strings.Builder
	for chunk := range gateway.Client(RoleRealizer).StreamWithMessages(context.Background(), []llm.Message{{Role: "user", Content: "hi"}}, 0.5) {
		if chunk.Err != "" {
			t.Fatalf("stream error: %s", chunk.Err)
		}
		text.WriteString(chunk.Text)
	}
	record, _ := gateway.LastRecord()
	if text.String() != "行，看着。" || record.Operation != "stream" || record.Role != RoleRealizer || record.Model != "realizer-model" || record.TotalTokens != 7 || record.UsageMissing || record.Error != "" {
		t.Fatalf("text=%q record=%+v", text.String(), record)
	}
}

func TestGatewayNilClientFailsGracefully(t *testing.T) {
	gateway := New(nil, "", "")
	client := gateway.Client(RoleRealizer)
	if _, err := client.GenerateWithMessages(context.Background(), nil, 0.5); err == nil {
		t.Fatal("expected error for missing base client")
	}
	record, _ := gateway.LastRecord()
	if record.Error == "" || record.Fallback != "deterministic_fallback" {
		t.Fatalf("record = %+v", record)
	}
	var gotErr string
	for chunk := range client.StreamWithMessages(context.Background(), nil, 0.5) {
		gotErr = chunk.Err
	}
	if gotErr == "" {
		t.Fatal("expected stream error for missing base client")
	}
}
