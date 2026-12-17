package tts

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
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
	DefaultBaseURL      = "https://api.breeze.blue"
	DefaultModel        = "breeze-tts-2"
	DefaultLanguage     = "zh"
	DefaultVoice        = "voc_d7fhsuhdaptx"
	StreamSampleRate    = 24000
	defaultMaxAttempts  = 3
	defaultMaxConcurrency = 2
)

var ErrNotConfigured = errors.New("tts provider is not configured")

// WordTimestamp mirrors Breeze's incremental word alignment entry.
type WordTimestamp struct {
	Index int     `json:"index"`
	Word  string  `json:"word"`
	Start float64 `json:"start"`
	End   float64 `json:"end"`
}

// StreamChunk is one decoded NDJSON row from the Breeze stream endpoint.
type StreamChunk struct {
	Audio          []byte
	WordTimestamps []WordTimestamp
	Done           bool
	Err            string
}

type Client struct {
	apiKey         string
	baseURL        string
	model          string
	language       string
	voice          string
	httpClient     *http.Client
	mockAudio      []byte
	breaker        *resilience.CircuitBreaker
	sem            chan struct{}
	maxConcurrency int
	retryDelay     time.Duration
}

func NewClient(apiKey string) *Client {
	client := &Client{
		apiKey:         strings.TrimSpace(apiKey),
		baseURL:        DefaultBaseURL,
		model:          DefaultModel,
		language:       DefaultLanguage,
		voice:          DefaultVoice,
		httpClient:     &http.Client{Timeout: 30 * time.Second},
		breaker:        resilience.NewCircuitBreaker(3, 10*time.Second),
		maxConcurrency: defaultMaxConcurrency,
		retryDelay:     200 * time.Millisecond,
	}
	client.sem = make(chan struct{}, client.maxConcurrency)
	return client
}

func NewMockClient(audio []byte) *Client {
	client := &Client{
		mockAudio:      append([]byte(nil), audio...),
		breaker:        resilience.NewCircuitBreaker(3, 10*time.Second),
		maxConcurrency: defaultMaxConcurrency,
		retryDelay:     10 * time.Millisecond,
	}
	client.sem = make(chan struct{}, client.maxConcurrency)
	return client
}

func (c *Client) WithBaseURL(baseURL string) *Client {
	if c == nil {
		return c
	}
	baseURL = strings.TrimSpace(baseURL)
	if baseURL != "" {
		c.baseURL = strings.TrimRight(baseURL, "/")
	}
	return c
}

func (c *Client) WithHTTPClient(httpClient *http.Client) *Client {
	if c != nil && httpClient != nil {
		c.httpClient = httpClient
	}
	return c
}

func (c *Client) WithModel(model string) *Client {
	if c != nil && strings.TrimSpace(model) != "" {
		c.model = strings.TrimSpace(model)
	}
	return c
}

func (c *Client) WithVoice(voice string) *Client {
	if c != nil && strings.TrimSpace(voice) != "" {
		c.voice = strings.TrimSpace(voice)
	}
	return c
}

func (c *Client) WithLanguage(language string) *Client {
	if c != nil && strings.TrimSpace(language) != "" {
		c.language = strings.TrimSpace(language)
	}
	return c
}

// WithMaxConcurrency clamps the connection-level concurrency to Breeze's cap of 2.
func (c *Client) WithMaxConcurrency(limit int) *Client {
	if c == nil {
		return c
	}
	if limit <= 0 {
		limit = defaultMaxConcurrency
	}
	if limit > defaultMaxConcurrency {
		limit = defaultMaxConcurrency
	}
	c.maxConcurrency = limit
	c.sem = make(chan struct{}, limit)
	return c
}

func (c *Client) CircuitState() resilience.State {
	if c == nil {
		return resilience.StateOpen
	}
	return c.breaker.State()
}

type SynthesizeResult struct {
	AudioData []byte
	Duration  time.Duration
	MimeType  string
}

// Synthesize calls Breeze's non-streaming endpoint and returns encoded audio.
func (c *Client) Synthesize(ctx context.Context, text, voiceID string) (*SynthesizeResult, error) {
	return c.SynthesizeWithInstruction(ctx, text, voiceID, "")
}

// SynthesizeWithInstruction is kept for compatibility with the legacy speech
// interface; Breeze's non-streaming payload does not accept a free-form
// performance instruction, so the instruction is intentionally ignored.
func (c *Client) SynthesizeWithInstruction(ctx context.Context, text, voiceID, _ string) (*SynthesizeResult, error) {
	start := time.Now()
	if c == nil {
		return nil, ErrNotConfigured
	}
	if len(c.mockAudio) > 0 {
		return &SynthesizeResult{AudioData: append([]byte(nil), c.mockAudio...), Duration: time.Since(start), MimeType: "audio/mpeg"}, nil
	}
	if strings.TrimSpace(c.apiKey) == "" {
		return nil, ErrNotConfigured
	}
	clean := CleanText(text)
	if clean == "" {
		return nil, fmt.Errorf("tts text is required")
	}
	if err := c.breaker.Allow(time.Now().UTC()); err != nil {
		return nil, fmt.Errorf("tts unavailable: %w", err)
	}
	payload, _ := json.Marshal(map[string]string{
		"text":          clean,
		"model_id":      defaultString(c.model, DefaultModel),
		"language_code": defaultString(c.language, DefaultLanguage),
	})
	url := fmt.Sprintf("%s/v1/text-to-speech/%s?output_format=mp3", strings.TrimRight(c.baseURL, "/"), c.resolveVoice(voiceID))

	var lastErr error
	for attempt := 0; attempt < defaultMaxAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
		if err != nil {
			return nil, fmt.Errorf("tts request: %w", err)
		}
		req.Header.Set("xi-api-key", c.apiKey)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "audio/mpeg")
		resp, err := c.httpClient.Do(req)
		if err != nil {
			lastErr = fmt.Errorf("tts request: %w", err)
			if attempt+1 < defaultMaxAttempts && !sleepWithContext(ctx, c.retryDelayFor(attempt)) {
				return nil, ctx.Err()
			}
			continue
		}
		if resp.StatusCode == http.StatusOK {
			audio, readErr := io.ReadAll(resp.Body)
			resp.Body.Close()
			if readErr != nil {
				c.breaker.Failure(time.Now().UTC())
				return nil, fmt.Errorf("tts read: %w", readErr)
			}
			if len(audio) == 0 {
				c.breaker.Failure(time.Now().UTC())
				return nil, fmt.Errorf("tts returned no audio")
			}
			c.breaker.Success()
			return &SynthesizeResult{AudioData: audio, Duration: time.Since(start), MimeType: "audio/mpeg"}, nil
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		resp.Body.Close()
		lastErr = fmt.Errorf("tts error %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
		if (resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500) && attempt+1 < defaultMaxAttempts {
			if !sleepWithContext(ctx, c.retryDelayFor(attempt)) {
				return nil, ctx.Err()
			}
			continue
		}
		break
	}
	c.breaker.Failure(time.Now().UTC())
	if lastErr == nil {
		lastErr = fmt.Errorf("tts request failed")
	}
	return nil, lastErr
}

// SynthesizeStream requests Breeze's PCM16 24kHz NDJSON stream. The returned
// channel carries decoded PCM chunks with word timestamps and closes after a
// final Done chunk (or Err chunk on failure).
func (c *Client) SynthesizeStream(ctx context.Context, text, voiceID string) (<-chan StreamChunk, error) {
	if c == nil {
		return nil, ErrNotConfigured
	}
	if len(c.mockAudio) > 0 {
		ch := make(chan StreamChunk, 2)
		go func() {
			defer close(ch)
			select {
			case ch <- StreamChunk{Audio: append([]byte(nil), c.mockAudio...)}:
			case <-ctx.Done():
				return
			}
			select {
			case ch <- StreamChunk{Done: true}:
			case <-ctx.Done():
			}
		}()
		return ch, nil
	}
	if strings.TrimSpace(c.apiKey) == "" {
		return nil, ErrNotConfigured
	}
	clean := CleanText(text)
	if clean == "" {
		return nil, fmt.Errorf("tts text is required")
	}
	if err := c.breaker.Allow(time.Now().UTC()); err != nil {
		return nil, fmt.Errorf("tts unavailable: %w", err)
	}
	ch := make(chan StreamChunk, 8)
	go func() {
		defer close(ch)
		if c.sem != nil {
			select {
			case c.sem <- struct{}{}:
				defer func() { <-c.sem }()
			case <-ctx.Done():
				return
			}
		}
		err := c.streamOnce(ctx, clean, c.resolveVoice(voiceID), ch)
		if err != nil {
			if ctx.Err() == nil || !errors.Is(err, context.Canceled) {
				c.breaker.Failure(time.Now().UTC())
			}
			select {
			case ch <- StreamChunk{Err: err.Error()}:
			case <-ctx.Done():
			}
			return
		}
		select {
		case ch <- StreamChunk{Done: true}:
		case <-ctx.Done():
		}
	}()
	return ch, nil
}

func (c *Client) streamOnce(ctx context.Context, text, voice string, ch chan<- StreamChunk) error {
	payload, _ := json.Marshal(map[string]string{
		"text":          text,
		"model_id":      defaultString(c.model, DefaultModel),
		"language_code": defaultString(c.language, DefaultLanguage),
	})
	url := fmt.Sprintf("%s/v1/text-to-speech/%s/stream/with-timestamps?output_format=pcm", strings.TrimRight(c.baseURL, "/"), voice)
	var lastErr error
	for attempt := 0; attempt < defaultMaxAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
		if err != nil {
			return fmt.Errorf("tts stream request: %w", err)
		}
		req.Header.Set("xi-api-key", c.apiKey)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/x-ndjson")
		resp, err := c.httpClient.Do(req)
		if err != nil {
			lastErr = fmt.Errorf("tts stream request: %w", err)
			if attempt+1 < defaultMaxAttempts && sleepWithContext(ctx, c.retryDelayFor(attempt)) {
				continue
			}
			return lastErr
		}
		if resp.StatusCode != http.StatusOK {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
			resp.Body.Close()
			lastErr = fmt.Errorf("tts stream error %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
			if (resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500) && attempt+1 < defaultMaxAttempts {
				if sleepWithContext(ctx, c.retryDelayFor(attempt)) {
					continue
				}
				return ctx.Err()
			}
			return lastErr
		}
		c.breaker.Success()
		sawAudio := false
		scanner := bufio.NewScanner(resp.Body)
		scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
		for scanner.Scan() {
			if err := ctx.Err(); err != nil {
				resp.Body.Close()
				return err
			}
			line := strings.TrimSpace(scanner.Text())
			if line == "" {
				continue
			}
			var row struct {
				AudioBase64   string          `json:"audio_base64"`
				WordTimestamps []WordTimestamp `json:"word_timestamps"`
			}
			if err := json.Unmarshal([]byte(line), &row); err != nil {
				resp.Body.Close()
				return fmt.Errorf("tts stream decode: %w", err)
			}
			var audio []byte
			if strings.TrimSpace(row.AudioBase64) != "" {
				audio, err = base64.StdEncoding.DecodeString(strings.TrimSpace(row.AudioBase64))
				if err != nil {
					resp.Body.Close()
					return fmt.Errorf("tts stream decode audio: %w", err)
				}
				if len(audio) > 0 {
					sawAudio = true
				}
			}
			if len(audio) == 0 && len(row.WordTimestamps) == 0 {
				continue
			}
			select {
			case ch <- StreamChunk{Audio: audio, WordTimestamps: row.WordTimestamps}:
			case <-ctx.Done():
				resp.Body.Close()
				return ctx.Err()
			}
		}
		scanErr := scanner.Err()
		resp.Body.Close()
		if scanErr != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("tts stream read: %w", scanErr)
		}
		if !sawAudio {
			return fmt.Errorf("tts stream returned no audio")
		}
		return nil
	}
	return lastErr
}

func (c *Client) resolveVoice(voiceID string) string {
	voice := strings.TrimSpace(voiceID)
	if voice == "" || strings.HasPrefix(voice, "cgSg") {
		voice = defaultString(c.voice, DefaultVoice)
	}
	return voice
}

func (c *Client) retryDelayFor(attempt int) time.Duration {
	delay := c.retryDelay
	if delay <= 0 {
		delay = 200 * time.Millisecond
	}
	return delay * time.Duration(attempt+1)
}

func sleepWithContext(ctx context.Context, delay time.Duration) bool {
	if delay <= 0 {
		return true
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}

// CleanText removes markup that should not be spoken while preserving natural
// Chinese punctuation.
func CleanText(text string) string {
	value := strings.TrimSpace(text)
	value = strings.ReplaceAll(value, "\r", " ")
	value = strings.ReplaceAll(value, "\n", " ")
	value = strings.Join(strings.Fields(value), " ")
	return value
}

func defaultString(value, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}
