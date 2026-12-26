package encyclopedia

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Reranker 抽象 SiliconFlow /v1/rerank 精排能力（默认 Qwen/Qwen3-Reranker-0.6B）。
type Reranker interface {
	Rerank(ctx context.Context, query string, docs []string, topN int) ([]RerankScore, error)
}

type RerankScore struct {
	Index int     `json:"index"`
	Score float64 `json:"relevance_score"`
}

type SiliconFlowReranker struct {
	baseURL    string
	model      string
	apiKey     string
	httpClient *http.Client
}

func NewSiliconFlowReranker(baseURL, model, apiKey string) *SiliconFlowReranker {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = "https://api.siliconflow.cn/v1"
	}
	if strings.TrimSpace(model) == "" {
		model = "Qwen/Qwen3-Reranker-0.6B"
	}
	return &SiliconFlowReranker{
		baseURL: strings.TrimRight(baseURL, "/"),
		model:   model,
		apiKey:  strings.TrimSpace(apiKey),
		httpClient: &http.Client{
			Timeout: 4 * time.Second,
		},
	}
}

func (r *SiliconFlowReranker) Enabled() bool {
	return r != nil && r.apiKey != ""
}

func (r *SiliconFlowReranker) Rerank(ctx context.Context, query string, docs []string, topN int) ([]RerankScore, error) {
	if !r.Enabled() {
		return nil, fmt.Errorf("reranker api key not configured")
	}
	if len(docs) == 0 {
		return nil, nil
	}
	if topN <= 0 || topN > len(docs) {
		topN = len(docs)
	}
	payload := map[string]any{
		"model":     r.model,
		"query":     query,
		"documents": docs,
		"top_n":     topN,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.baseURL+"/rerank", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+r.apiKey)

	resp, err := r.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("rerank http %d: %s", resp.StatusCode, strings.TrimSpace(string(respBytes)))
	}
	var parsed struct {
		Results []RerankScore `json:"results"`
	}
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return nil, fmt.Errorf("decode rerank response: %w", err)
	}
	return parsed.Results, nil
}
