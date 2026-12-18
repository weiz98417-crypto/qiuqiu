package modelgateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"qiuqiu/internal/llm"
)

func TestEmbeddingRoleReturnsVectorsAndRecordsSanitizedUsage(t *testing.T) {
	var requests int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.URL.Path != "/embeddings" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer embed-secret" {
			t.Errorf("missing bearer auth header")
		}
		var body struct {
			Model string   `json:"model"`
			Input []string `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
		}
		if body.Model != "embed-v1" || len(body.Input) != 1 || body.Input[0] != "敏感原文输入" {
			t.Errorf("request body = %+v", body)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data":  []map[string]any{{"index": 0, "embedding": []float32{0.5, 0.5, 0}}},
			"usage": map[string]any{"prompt_tokens": 4, "total_tokens": 4},
		})
	}))
	defer server.Close()

	gateway := New(nil, "", "").ConfigureEmbedding(EmbeddingConfig{
		BaseURL: server.URL, APIKey: "embed-secret", Model: "embed-v1", Timeout: time.Second,
	})
	if !gateway.EmbeddingConfigured() || gateway.EmbeddingModel() != "embed-v1" {
		t.Fatal("embedding should be configured")
	}
	result, err := gateway.Embed(context.Background(), "敏感原文输入")
	if err != nil {
		t.Fatalf("embed: %v", err)
	}
	if len(result.Vector) != 3 || result.Dimensions != 3 || result.Model != "embed-v1" || result.PromptTokens != 4 || result.TotalTokens != 4 || result.UsageMissing {
		t.Fatalf("result = %+v", result)
	}
	if requests != 1 {
		t.Fatalf("requests = %d", requests)
	}
	record, ok := gateway.LastRecord()
	if !ok || record.Role != RoleEmbedding || record.Operation != "embeddings" || record.Model != "embed-v1" || record.TotalTokens != 4 || record.PromptTokens != 4 || record.Error != "" || record.LatencyMS < 0 {
		t.Fatalf("record = %+v ok=%v", record, ok)
	}
	serialized, _ := json.Marshal(record)
	if strings.Contains(string(serialized), "敏感原文输入") || strings.Contains(string(serialized), "embed-secret") {
		t.Fatalf("record leaked sensitive data: %s", serialized)
	}
}

func TestEmbeddingDisabledWithoutCredentialsMakesNoRequest(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
	}))
	defer server.Close()
	for _, cfg := range []EmbeddingConfig{
		{BaseURL: server.URL, APIKey: "", Model: "embed-v1"},
		{BaseURL: server.URL, APIKey: "key", Model: ""},
		{BaseURL: "", APIKey: "key", Model: "embed-v1"},
	} {
		gateway := New(llm.NewClient("http://unused.invalid", "key", "model"), "model", "").ConfigureEmbedding(cfg)
		if gateway.EmbeddingConfigured() {
			t.Fatalf("config %+v should be disabled", cfg)
		}
		if _, err := gateway.Embed(context.Background(), "hello"); !errors.Is(err, ErrEmbeddingNotConfigured) {
			t.Fatalf("error = %v, want ErrEmbeddingNotConfigured", err)
		}
	}
	var unconfigured *Gateway = New(nil, "", "")
	if unconfigured.EmbeddingConfigured() {
		t.Fatal("gateway without embedding config must not report configured")
	}
	if _, err := unconfigured.Embed(context.Background(), "hello"); !errors.Is(err, ErrEmbeddingNotConfigured) {
		t.Fatalf("nil gateway embedding error = %v", err)
	}
	if requests.Load() != 0 {
		t.Fatalf("requests = %d, want 0", requests.Load())
	}
}

func TestEmbeddingErrorsTimeoutsInvalidResponsesAndCircuitBreaker(t *testing.T) {
	t.Run("429 and 5xx", func(t *testing.T) {
		for _, status := range []int{http.StatusTooManyRequests, http.StatusBadGateway} {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(status)
				_, _ = w.Write([]byte("provider error with sensitive echo")) // must not be copied into errors
			}))
			gateway := New(nil, "", "").ConfigureEmbedding(EmbeddingConfig{BaseURL: server.URL, APIKey: "secret-key", Model: "embed-v1", Timeout: time.Second})
			_, err := gateway.Embed(context.Background(), "敏感输入")
			if err == nil || !strings.Contains(err.Error(), itoa(status)) {
				t.Fatalf("status %d error = %v", status, err)
			}
			record, _ := gateway.LastRecord()
			if record.Error == "" || record.Fallback == "" || strings.Contains(record.Error, "敏感输入") || strings.Contains(record.Error, "secret-key") || strings.Contains(record.Error, "sensitive echo") {
				t.Fatalf("status %d record = %+v", status, record)
			}
			server.Close()
		}
	})
	t.Run("timeout", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
			case <-time.After(2 * time.Second):
			}
		}))
		defer server.Close()
		gateway := New(nil, "", "").ConfigureEmbedding(EmbeddingConfig{BaseURL: server.URL, APIKey: "key", Model: "embed-v1", Timeout: 30 * time.Millisecond})
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
		defer cancel()
		if _, err := gateway.Embed(ctx, "hello"); err == nil {
			t.Fatal("expected timeout error")
		}
		record, _ := gateway.LastRecord()
		if record.Fallback != "timeout" || !strings.Contains(record.Error, "deadline") {
			t.Fatalf("timeout record = %+v", record)
		}
	})
	t.Run("invalid responses", func(t *testing.T) {
		cases := []struct {
			name string
			body string
		}{
			{"not json", "nope"},
			{"empty data", `{"data":[]}`},
			{"missing vector", `{"data":[{"index":0,"embedding":[]}]}`},
			{"count mismatch", `{"data":[{"index":0,"embedding":[1,2]}]}`},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					_, _ = w.Write([]byte(tc.body))
				}))
				defer server.Close()
				gateway := New(nil, "", "").ConfigureEmbedding(EmbeddingConfig{BaseURL: server.URL, APIKey: "key", Model: "embed-v1", Timeout: time.Second})
				if tc.name == "count mismatch" {
					if _, err := gateway.EmbedBatch(context.Background(), []string{"a", "b"}); err == nil {
						t.Fatal("expected count mismatch error")
					}
				} else if _, err := gateway.Embed(context.Background(), "a"); err == nil {
					t.Fatal("expected invalid response error")
				}
				record, _ := gateway.LastRecord()
				if record.Fallback != "invalid_response" || record.Error == "" {
					t.Fatalf("invalid response record = %+v", record)
				}
			})
		}
	})
	t.Run("circuit opens after three failures", func(t *testing.T) {
		var requests atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests.Add(1)
			w.WriteHeader(http.StatusInternalServerError)
		}))
		defer server.Close()
		gateway := New(nil, "", "").ConfigureEmbedding(EmbeddingConfig{BaseURL: server.URL, APIKey: "key", Model: "embed-v1", Timeout: time.Second})
		for i := 0; i < 4; i++ {
			_, _ = gateway.Embed(context.Background(), "hello")
		}
		record, _ := gateway.LastRecord()
		if requests.Load() != 3 || record.Fallback != "circuit_open" || !strings.Contains(record.Error, "embedding unavailable") {
			t.Fatalf("requests=%d record=%+v", requests.Load(), record)
		}
	})
}

func TestEmbeddingBatchesInputsInBoundedChunksAndPreservesOrder(t *testing.T) {
	var batchSizes []int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model string   `json:"model"`
			Input []string `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		batchSizes = append(batchSizes, len(body.Input))
		data := make([]map[string]any, len(body.Input))
		for index := range body.Input {
			// Return in reverse order with explicit indexes to verify ordering.
			target := len(body.Input) - 1 - index
			data[index] = map[string]any{"index": target, "embedding": []float32{float32(target), 1}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data":  data,
			"usage": map[string]any{"prompt_tokens": len(body.Input), "total_tokens": len(body.Input)},
		})
	}))
	defer server.Close()
	gateway := New(nil, "", "").ConfigureEmbedding(EmbeddingConfig{BaseURL: server.URL, APIKey: "key", Model: "embed-v1", Timeout: time.Second})
	inputs := make([]string, 20)
	for index := range inputs {
		inputs[index] = "input-" + itoa(index)
	}
	results, err := gateway.EmbedBatch(context.Background(), inputs)
	if err != nil {
		t.Fatalf("embed batch: %v", err)
	}
	if len(results) != 20 {
		t.Fatalf("results = %d", len(results))
	}
	if len(batchSizes) != 2 || batchSizes[0] != 16 || batchSizes[1] != 4 {
		t.Fatalf("batch sizes = %v, want [16 4]", batchSizes)
	}
	if results[19].Vector[0] != 3 || results[0].Vector[0] != 0 {
		t.Fatalf("order not preserved: first=%v last=%v", results[0].Vector, results[19].Vector)
	}
}

func itoa(value int) string {
	return strconv.Itoa(value)
}
