package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"time"
)

// WebSearchClient 封装 MiMo 原生服务端 web_search 工具（mimo-v2.6-flash），
// 具备运行时热开关与“赛中进行中禁搜防剧透”纪律。
type WebSearchClient struct {
	baseURL    string
	apiKey     string
	model      string
	httpClient *http.Client
	enabled    atomic.Bool
}

func NewWebSearchClient(baseURL, apiKey, model string, defaultEnabled bool) *WebSearchClient {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = "https://api.xiaomimimo.com/v1"
	}
	if strings.TrimSpace(model) == "" {
		model = "mimo-v2.6-flash"
	}
	c := &WebSearchClient{
		baseURL: strings.TrimRight(baseURL, "/"),
		apiKey:  strings.TrimSpace(apiKey),
		model:   model,
		httpClient: &http.Client{
			Timeout: 18 * time.Second,
		},
	}
	c.enabled.Store(defaultEnabled)
	return c
}

func (c *WebSearchClient) Enabled() bool {
	return c != nil && c.apiKey != "" && c.enabled.Load()
}

func (c *WebSearchClient) SetEnabled(v bool) {
	if c != nil {
		c.enabled.Store(v)
	}
}

// Search 调用 MiMo 原生 web_search 工具获取近期足球事实摘要（若比赛进行中由调用方禁止触发）。
func (c *WebSearchClient) Search(ctx context.Context, query string) (string, error) {
	if !c.Enabled() {
		return "", fmt.Errorf("web search disabled or unconfigured")
	}
	payload := map[string]any{
		"model": c.model,
		"messages": []map[string]string{
			{
				"role":    "system",
				"content": "你是客观足球资料检索器。用中文在 3 句以内总结查到的最新足球客观事实，注明时间口径；查不到就明确说明未查到，绝不编造。",
			},
			{
				"role":    "user",
				"content": query,
			},
		},
		"tools":       []map[string]any{{"type": "web_search"}},
		"max_tokens":  260,
		"temperature": 0.2,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	req.Header.Set("api-key", c.apiKey)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("web_search http %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", err
	}
	if len(parsed.Choices) == 0 {
		return "", fmt.Errorf("empty web_search response")
	}
	return StripToolCallTags(parsed.Choices[0].Message.Content), nil
}
