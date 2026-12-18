package modelgateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"qiuqiu/internal/resilience"
)

const (
	RoleEmbedding = "embedding"

	maxEmbeddingBatchInputs = 16
)

var ErrEmbeddingNotConfigured = errors.New("embedding client is not configured")

// EmbeddingConfig configures the OpenAI-compatible /embeddings role. Empty
// APIKey or Model disables outbound embedding calls.
type EmbeddingConfig struct {
	BaseURL string
	APIKey  string
	Model   string
	Timeout time.Duration
}

// EmbedResult carries one embedding vector plus sanitized accounting metadata.
type EmbedResult struct {
	Vector       []float32
	Model        string
	Dimensions   int
	PromptTokens int
	TotalTokens  int
	UsageMissing bool
	LatencyMS    int64
}

type embeddingRequest struct {
	Model string   `json:"model"`
	Input []string `json:"input"`
}

type embeddingResponse struct {
	Data []struct {
		Index     int       `json:"index"`
		Embedding []float32 `json:"embedding"`
	} `json:"data"`
	Usage struct {
		PromptTokens int `json:"prompt_tokens"`
		TotalTokens  int `json:"total_tokens"`
	} `json:"usage"`
}

// ConfigureEmbedding enables the embedding role. It is safe to call at startup
// and keeps the existing chat role configuration unchanged.
func (gateway *Gateway) ConfigureEmbedding(cfg EmbeddingConfig) *Gateway {
	if gateway == nil {
		return nil
	}
	cfg.BaseURL = strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	cfg.APIKey = strings.TrimSpace(cfg.APIKey)
	cfg.Model = strings.TrimSpace(cfg.Model)
	if cfg.Timeout <= 0 {
		cfg.Timeout = 3 * time.Second
	}
	gateway.mu.Lock()
	defer gateway.mu.Unlock()
	gateway.embedding = cfg
	gateway.embeddingClient = &http.Client{Timeout: cfg.Timeout}
	gateway.embeddingBreaker = resilience.NewCircuitBreaker(3, 10*time.Second)
	return gateway
}

func (gateway *Gateway) EmbeddingConfigured() bool {
	if gateway == nil {
		return false
	}
	gateway.mu.Lock()
	defer gateway.mu.Unlock()
	return gateway.embeddingConfiguredLocked()
}

func (gateway *Gateway) EmbeddingModel() string {
	if gateway == nil {
		return ""
	}
	gateway.mu.Lock()
	defer gateway.mu.Unlock()
	return gateway.embedding.Model
}

func (gateway *Gateway) embeddingConfiguredLocked() bool {
	return gateway.embedding.BaseURL != "" && gateway.embedding.APIKey != "" && gateway.embedding.Model != "" && gateway.embeddingClient != nil
}

// Embed returns one vector for a single input without logging the input text.
func (gateway *Gateway) Embed(ctx context.Context, input string) (EmbedResult, error) {
	results, err := gateway.EmbedBatch(ctx, []string{input})
	if err != nil {
		return EmbedResult{}, err
	}
	if len(results) != 1 {
		return EmbedResult{}, errors.New("embedding returned unexpected result count")
	}
	return results[0], nil
}

// EmbedBatch splits inputs into bounded chunks and calls POST {base}/embeddings
// for each chunk. Errors and accounting records never contain input text or the
// API key.
func (gateway *Gateway) EmbedBatch(ctx context.Context, inputs []string) ([]EmbedResult, error) {
	if !gateway.EmbeddingConfigured() {
		return nil, ErrEmbeddingNotConfigured
	}
	if len(inputs) == 0 {
		return nil, nil
	}
	results := make([]EmbedResult, 0, len(inputs))
	for start := 0; start < len(inputs); start += maxEmbeddingBatchInputs {
		end := start + maxEmbeddingBatchInputs
		if end > len(inputs) {
			end = len(inputs)
		}
		chunk, err := gateway.embedChunk(ctx, inputs[start:end])
		if err != nil {
			return nil, err
		}
		results = append(results, chunk...)
	}
	return results, nil
}

func (gateway *Gateway) embedChunk(ctx context.Context, inputs []string) ([]EmbedResult, error) {
	start := gateway.nowTime()
	gateway.mu.Lock()
	cfg := gateway.embedding
	client := gateway.embeddingClient
	breaker := gateway.embeddingBreaker
	gateway.mu.Unlock()
	if client == nil || breaker == nil || cfg.BaseURL == "" || cfg.APIKey == "" || cfg.Model == "" {
		return nil, ErrEmbeddingNotConfigured
	}
	record := CallRecord{Role: RoleEmbedding, Model: cfg.Model, Operation: "embeddings"}
	fail := func(err error, fallback string) ([]EmbedResult, error) {
		record.LatencyMS = int64(gateway.nowTime().Sub(start).Milliseconds())
		record.Error = err.Error()
		record.Fallback = fallback
		gateway.record(record)
		return nil, err
	}
	if len(inputs) == 0 {
		return nil, nil
	}
	for _, input := range inputs {
		if strings.TrimSpace(input) == "" {
			return fail(errors.New("embedding input is empty"), "invalid_response")
		}
	}
	if err := breaker.Allow(time.Now().UTC()); err != nil {
		return fail(fmt.Errorf("embedding unavailable: %w", err), "circuit_open")
	}
	body, err := json.Marshal(embeddingRequest{Model: cfg.Model, Input: inputs})
	if err != nil {
		return fail(errors.New("embedding request encode failed"), "deterministic_fallback")
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.BaseURL+"/embeddings", bytes.NewReader(body))
	if err != nil {
		return fail(errors.New("embedding request build failed"), "deterministic_fallback")
	}
	httpReq.Header.Set("Content-Type", "application/json")
	setEmbeddingAuthHeaders(httpReq, cfg)
	resp, err := client.Do(httpReq)
	if err != nil {
		breaker.Failure(time.Now().UTC())
		if ctx.Err() != nil {
			return fail(ctx.Err(), fallbackForEmbeddingError(ctx.Err()))
		}
		return fail(fmt.Errorf("embedding request: %w", err), fallbackForEmbeddingError(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		breaker.Failure(time.Now().UTC())
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		statusErr := fmt.Errorf("embedding status %d", resp.StatusCode)
		return fail(statusErr, fallbackForEmbeddingError(statusErr))
	}
	var decoded embeddingResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&decoded); err != nil {
		breaker.Failure(time.Now().UTC())
		invalidErr := errors.New("embedding decode: invalid response")
		return fail(invalidErr, "invalid_response")
	}
	if len(decoded.Data) != len(inputs) {
		breaker.Failure(time.Now().UTC())
		invalidErr := errors.New("embedding invalid response: data count mismatch")
		return fail(invalidErr, "invalid_response")
	}
	allZeroIndex := true
	for _, item := range decoded.Data {
		if item.Index != 0 {
			allZeroIndex = false
			break
		}
	}
	ordered := make([]EmbedResult, len(inputs))
	seen := make([]bool, len(inputs))
	for position, item := range decoded.Data {
		index := item.Index
		if allZeroIndex {
			index = position
		}
		if index < 0 || index >= len(inputs) || seen[index] || len(item.Embedding) == 0 {
			breaker.Failure(time.Now().UTC())
			invalidErr := errors.New("embedding invalid response: malformed vector")
			return fail(invalidErr, "invalid_response")
		}
		seen[index] = true
		ordered[index] = EmbedResult{
			Vector:       append([]float32(nil), item.Embedding...),
			Model:        cfg.Model,
			Dimensions:   len(item.Embedding),
			PromptTokens: decoded.Usage.PromptTokens,
			TotalTokens:  decoded.Usage.TotalTokens,
			UsageMissing: decoded.Usage.PromptTokens == 0 && decoded.Usage.TotalTokens == 0,
			LatencyMS:    int64(gateway.nowTime().Sub(start).Milliseconds()),
		}
	}
	breaker.Success()
	record.PromptTokens = decoded.Usage.PromptTokens
	record.TotalTokens = decoded.Usage.TotalTokens
	record.UsageMissing = decoded.Usage.PromptTokens == 0 && decoded.Usage.TotalTokens == 0
	record.LatencyMS = int64(gateway.nowTime().Sub(start).Milliseconds())
	gateway.record(record)
	return ordered, nil
}

func setEmbeddingAuthHeaders(req *http.Request, cfg EmbeddingConfig) {
	if strings.Contains(cfg.BaseURL, "xiaomimimo.com") {
		req.Header.Set("api-key", cfg.APIKey)
		return
	}
	req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
}

func fallbackForEmbeddingError(err error) string {
	if err == nil {
		return ""
	}
	message := err.Error()
	switch {
	case strings.Contains(message, "embedding unavailable"):
		return "circuit_open"
	case strings.Contains(message, "context deadline exceeded"), strings.Contains(message, "timeout"), errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case strings.Contains(message, "invalid response"), strings.Contains(message, "decode"):
		return "invalid_response"
	default:
		return "embedding_failed"
	}
}
