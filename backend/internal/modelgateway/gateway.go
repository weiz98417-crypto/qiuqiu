package modelgateway

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"qiuqiu/internal/llm"
	"qiuqiu/internal/observability"
	"qiuqiu/internal/resilience"
)

const (
	RoleDefault  = "default"
	RoleRealizer = "realizer"
	RoleDirector = "director"
)

// CallRecord captures one model invocation for accounting/observability.
type CallRecord struct {
	Role             string `json:"role"`
	Model            string `json:"model"`
	Operation        string `json:"operation"`
	PromptTokens     int    `json:"promptTokens,omitempty"`
	CompletionTokens int    `json:"completionTokens,omitempty"`
	TotalTokens      int    `json:"totalTokens,omitempty"`
	UsageMissing     bool   `json:"usageMissing,omitempty"`
	LatencyMS        int64  `json:"latencyMs"`
	Error            string `json:"error,omitempty"`
	Fallback         string `json:"fallback,omitempty"`
}

// Gateway resolves per-role model configuration and records call accounting.
type Gateway struct {
	base          *llm.Client
	defaultModel  string
	realizerModel string
	now           func() time.Time

	mu       sync.Mutex
	records  []CallRecord
	max      int
	observer func(CallRecord)

	embedding        EmbeddingConfig
	embeddingClient  *http.Client
	embeddingBreaker *resilience.CircuitBreaker
}

func New(base *llm.Client, defaultModel, realizerModel string) *Gateway {
	return &Gateway{
		base:          base,
		defaultModel:  strings.TrimSpace(defaultModel),
		realizerModel: strings.TrimSpace(realizerModel),
		now:           time.Now,
		max:           200,
	}
}

func (gateway *Gateway) WithObserver(observer func(CallRecord)) *Gateway {
	if gateway != nil {
		gateway.observer = observer
	}
	return gateway
}

func (gateway *Gateway) ModelForRole(role string) string {
	if gateway == nil {
		return ""
	}
	if role == RoleRealizer && gateway.realizerModel != "" {
		return gateway.realizerModel
	}
	if gateway.defaultModel != "" {
		return gateway.defaultModel
	}
	if gateway.base != nil {
		return gateway.base.ModelName()
	}
	return ""
}

// Client returns a role-scoped wrapper. The underlying base client may be nil,
// in which case calls fail gracefully with a recorded error.
func (gateway *Gateway) Client(role string) *RoleClient {
	if gateway == nil {
		return nil
	}
	role = strings.TrimSpace(role)
	if role == "" {
		role = RoleDefault
	}
	model := gateway.ModelForRole(role)
	var underlying *llm.Client
	if gateway.base != nil {
		underlying = gateway.base.WithModel(model)
	}
	return &RoleClient{gateway: gateway, role: role, client: underlying, model: model}
}

func (gateway *Gateway) Records() []CallRecord {
	if gateway == nil {
		return nil
	}
	gateway.mu.Lock()
	defer gateway.mu.Unlock()
	return append([]CallRecord(nil), gateway.records...)
}

func (gateway *Gateway) LastRecord() (CallRecord, bool) {
	if gateway == nil {
		return CallRecord{}, false
	}
	gateway.mu.Lock()
	defer gateway.mu.Unlock()
	if len(gateway.records) == 0 {
		return CallRecord{}, false
	}
	return gateway.records[len(gateway.records)-1], true
}

func (gateway *Gateway) record(record CallRecord) {
	if gateway == nil {
		return
	}
	gateway.mu.Lock()
	gateway.records = append(gateway.records, record)
	if len(gateway.records) > gateway.max {
		gateway.records = gateway.records[len(gateway.records)-gateway.max:]
	}
	observer := gateway.observer
	gateway.mu.Unlock()
	if observer != nil {
		observer(record)
	}
}

func (gateway *Gateway) nowTime() time.Time {
	if gateway != nil && gateway.now != nil {
		return gateway.now()
	}
	return time.Now()
}

// RoleClient implements the text generation surface used by the realizer and
// director-draft extractor while recording usage/latency/errors.
type RoleClient struct {
	gateway *Gateway
	role    string
	client  *llm.Client
	model   string
}

func (client *RoleClient) ModelName() string {
	if client == nil {
		return ""
	}
	return client.model
}

func (client *RoleClient) CircuitState() string {
	if client == nil || client.client == nil {
		return ""
	}
	return string(client.client.CircuitState())
}

func (client *RoleClient) GenerateWithMessages(ctx context.Context, messages []llm.Message, temperature float64) (*llm.GenerateResult, error) {
	return client.GenerateWithMessagesLimit(ctx, messages, temperature, 80)
}

func (client *RoleClient) GenerateWithMessagesLimit(ctx context.Context, messages []llm.Message, temperature float64, maxTokens int) (*llm.GenerateResult, error) {
	if client == nil {
		return nil, errors.New("model gateway client is not configured")
	}
	start := client.gateway.nowTime()
	ctx, span := observability.StartSpan(ctx, "model.generate", "role", client.role, "model", client.model)
	defer span.End(nil)
	if client.client == nil {
		err := errors.New("llm client is not configured")
		client.gateway.record(CallRecord{
			Role: client.role, Model: client.model, Operation: "generate",
			LatencyMS: int64(client.gateway.nowTime().Sub(start).Milliseconds()),
			Error:     err.Error(), Fallback: "deterministic_fallback",
		})
		span.SetAttribute("error", err.Error())
		return nil, err
	}
	result, err := client.client.GenerateWithMessagesLimit(ctx, messages, temperature, maxTokens)
	record := CallRecord{
		Role: client.role, Model: client.model, Operation: "generate",
		LatencyMS: int64(client.gateway.nowTime().Sub(start).Milliseconds()),
	}
	if err != nil {
		record.Error = err.Error()
		record.Fallback = fallbackForError(err)
		client.gateway.record(record)
		span.SetAttribute("error", err.Error())
		span.SetAttribute("fallback", record.Fallback)
		return nil, err
	}
	if result != nil {
		record.PromptTokens = result.PromptTokens
		record.CompletionTokens = result.CompletionTokens
		record.TotalTokens = result.TotalTokens
		record.UsageMissing = result.UsageMissing
		if result.Model != "" {
			record.Model = result.Model
		}
	}
	span.SetAttribute("promptTokens", record.PromptTokens)
	span.SetAttribute("completionTokens", record.CompletionTokens)
	span.SetAttribute("totalTokens", record.TotalTokens)
	span.SetAttribute("usageMissing", record.UsageMissing)
	client.gateway.record(record)
	return result, nil
}

func (client *RoleClient) StreamWithMessages(ctx context.Context, messages []llm.Message, temperature float64) <-chan llm.StreamChunk {
	if client == nil {
		ch := make(chan llm.StreamChunk, 1)
		ch <- llm.StreamChunk{Err: "model gateway client is not configured"}
		close(ch)
		return ch
	}
	out := make(chan llm.StreamChunk, 16)
	if client.client == nil {
		go func() {
			defer close(out)
			err := errors.New("llm client is not configured")
			client.gateway.record(CallRecord{
				Role: client.role, Model: client.model, Operation: "stream",
				Error: err.Error(), Fallback: "deterministic_fallback",
			})
			out <- llm.StreamChunk{Err: err.Error()}
		}()
		return out
	}
	start := client.gateway.nowTime()
	streamCtx, span := observability.StartSpan(ctx, "model.stream", "role", client.role, "model", client.model)
	source := client.client.StreamWithMessages(streamCtx, messages, temperature)
	go func() {
		defer close(out)
		record := CallRecord{Role: client.role, Model: client.model, Operation: "stream"}
		for chunk := range source {
			if chunk.Done {
				record.PromptTokens = chunk.PromptTokens
				record.CompletionTokens = chunk.CompletionTokens
				record.TotalTokens = chunk.TotalTokens
				record.UsageMissing = chunk.TotalTokens == 0 && chunk.PromptTokens == 0 && chunk.CompletionTokens == 0
			}
			if chunk.Err != "" {
				record.Error = chunk.Err
				record.Fallback = fallbackForError(errors.New(chunk.Err))
			}
			select {
			case out <- chunk:
			case <-ctx.Done():
				if record.Error == "" {
					record.Error = ctx.Err().Error()
					record.Fallback = fallbackForError(ctx.Err())
				}
				record.LatencyMS = int64(client.gateway.nowTime().Sub(start).Milliseconds())
				span.SetAttribute("error", record.Error)
				span.SetAttribute("totalTokens", record.TotalTokens)
				span.End(nil)
				client.gateway.record(record)
				return
			}
		}
		record.LatencyMS = int64(client.gateway.nowTime().Sub(start).Milliseconds())
		if record.Error != "" {
			span.SetAttribute("error", record.Error)
		}
		span.SetAttribute("promptTokens", record.PromptTokens)
		span.SetAttribute("completionTokens", record.CompletionTokens)
		span.SetAttribute("totalTokens", record.TotalTokens)
		span.SetAttribute("usageMissing", record.UsageMissing)
		span.End(nil)
		client.gateway.record(record)
	}()
	return out
}

func fallbackForError(err error) string {
	if err == nil {
		return ""
	}
	message := err.Error()
	switch {
	case strings.Contains(message, "llm unavailable"):
		return "circuit_open"
	case strings.Contains(message, "context deadline exceeded"), strings.Contains(message, "timeout"):
		return "timeout"
	default:
		return "deterministic_fallback"
	}
}
