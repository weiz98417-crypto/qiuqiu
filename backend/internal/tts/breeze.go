// breeze.go 实现 BreezeBlue HTTP 流式带词级时间戳 TTS 适配器（阶段 2，Q5 裁决）：
//   - 端点：POST {baseURL}/v1/text-to-speech/{voice}/stream/with-timestamps?output_format=pcm
//   - 模型：breeze-tts-2，默认小知音色 voc_d7fhsuhdaptx
//   - 输出：24 kHz 单声道裸 PCM16 + 原生 word_timestamps（喂给 lipsync-text.js）
//   - 工程护栏：严格 2 路并发信号量（防 429）、PCM16 增益补偿（默认 2.5× 限幅防削顶）、
//     context 取消立即中断 HTTP 流、单句已出声中途出错绝不回落混声。
package tts

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	"qiuqiu/internal/resilience"
)

const (
	DefaultBreezeBaseURL = "https://api.breeze.blue"
	DefaultBreezeModel   = "breeze-tts-2"
	DefaultBreezeVoice   = "voc_d7fhsuhdaptx"
	DefaultBreezeGain    = 2.5
	breezeMaxConcurrent  = 2
)

type BreezeClient struct {
	apiKey     string
	baseURL    string
	model      string
	voice      string
	language   string
	gain       float64
	httpClient *http.Client
	breaker    *resilience.CircuitBreaker
	sem        chan struct{}
	usageUnits atomic.Int64
}

func NewBreezeClient(apiKey string) *BreezeClient {
	return &BreezeClient{
		apiKey:   strings.TrimSpace(apiKey),
		baseURL:  DefaultBreezeBaseURL,
		model:    DefaultBreezeModel,
		voice:    DefaultBreezeVoice,
		language: "zh",
		gain:     DefaultBreezeGain,
		httpClient: &http.Client{
			Timeout: 30 * time.Second,
		},
		breaker: resilience.NewCircuitBreaker(3, 10*time.Second),
		sem:     make(chan struct{}, breezeMaxConcurrent),
	}
}

func (c *BreezeClient) WithBaseURL(baseURL string) *BreezeClient {
	if strings.TrimSpace(baseURL) != "" {
		c.baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	}
	return c
}

func (c *BreezeClient) WithModel(model string) *BreezeClient {
	if strings.TrimSpace(model) != "" {
		c.model = strings.TrimSpace(model)
	}
	return c
}

func (c *BreezeClient) WithVoice(voice string) *BreezeClient {
	if strings.TrimSpace(voice) != "" {
		c.voice = strings.TrimSpace(voice)
	}
	return c
}

func (c *BreezeClient) WithGain(gain float64) *BreezeClient {
	if gain > 0 && !math.IsNaN(gain) && !math.IsInf(gain, 0) {
		c.gain = gain
	}
	return c
}

func (c *BreezeClient) WithHTTPClient(hc *http.Client) *BreezeClient {
	if hc != nil {
		c.httpClient = hc
	}
	return c
}

// UsageUnits 返回本进程累计字符计费单位（中文与全角标点计 2，其余计 1，供运营台观测）。
func (c *BreezeClient) UsageUnits() int64 {
	if c == nil {
		return 0
	}
	return c.usageUnits.Load()
}

// CountUsageUnits 按 BreezeBlue 口径估算单次合成字符单位。
func CountUsageUnits(text string) int64 {
	var total int64
	for _, r := range text {
		if unicode.IsSpace(r) {
			continue
		}
		if r > 0xFF {
			total += 2
		} else {
			total++
		}
	}
	return total
}

// ScalePCM16LEInPlace 对 16-bit 小端 PCM 逐样本做增益补偿并限幅到 [-32768, 32767]。
func ScalePCM16LEInPlace(pcm []byte, gain float64) {
	if math.Abs(gain-1.0) < 1e-6 {
		return
	}
	for i := 0; i+1 < len(pcm); i += 2 {
		s := int16(binary.LittleEndian.Uint16(pcm[i : i+2]))
		scaled := math.Round(float64(s) * gain)
		if scaled > 32767 {
			scaled = 32767
		} else if scaled < -32768 {
			scaled = -32768
		}
		binary.LittleEndian.PutUint16(pcm[i:i+2], uint16(int16(scaled)))
	}
}

// SynthesizeStreamDetailed 实现 StreamingSynthesizer：直连 BreezeBlue NDJSON 流，
// 同步交付 24kHz PCM16 增益分片与原生 word_timestamps；取消立即断流，绝不中途混声。
func (c *BreezeClient) SynthesizeStreamDetailed(ctx context.Context, text string, opts VoiceOpts, onChunk func(StreamChunk) error) error {
	if c == nil || c.apiKey == "" {
		return ErrNotConfigured
	}
	clean := strings.TrimSpace(text)
	if clean == "" {
		return nil
	}
	if onChunk == nil {
		onChunk = func(StreamChunk) error { return nil }
	}
	if err := c.breaker.Allow(time.Now().UTC()); err != nil {
		return fmt.Errorf("breeze tts unavailable: %w", err)
	}

	// 严格遵守 BreezeBlue 2 路并发上限
	select {
	case c.sem <- struct{}{}:
		defer func() { <-c.sem }()
	case <-ctx.Done():
		c.breaker.ReleaseProbe()
		return ctx.Err()
	}

	voice := c.voice
	if strings.TrimSpace(opts.Voice) != "" {
		voice = strings.TrimSpace(opts.Voice)
	}
	endpoint := fmt.Sprintf("%s/v1/text-to-speech/%s/stream/with-timestamps?output_format=pcm",
		c.baseURL, url.PathEscape(voice))

	payload := map[string]any{
		"text":          clean,
		"model_id":      c.model,
		"language_code": c.language,
	}
	if strings.TrimSpace(opts.Instruction) != "" {
		payload["instruction"] = strings.TrimSpace(opts.Instruction)
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		c.breaker.ReleaseProbe()
		return err
	}

	c.usageUnits.Add(CountUsageUnits(clean))

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		c.breaker.ReleaseProbe()
		return err
	}
	req.Header.Set("xi-api-key", c.apiKey)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			c.breaker.ReleaseProbe()
			return ctx.Err()
		}
		c.breaker.Failure(time.Now().UTC())
		return fmt.Errorf("breeze stream request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		detail, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		if resp.StatusCode >= 500 || resp.StatusCode == 429 {
			c.breaker.Failure(time.Now().UTC())
		} else {
			c.breaker.ReleaseProbe()
		}
		return fmt.Errorf("breeze stream http %d: %s", resp.StatusCode, strings.TrimSpace(string(detail)))
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	emitted := false

	for scanner.Scan() {
		if ctx.Err() != nil {
			c.breaker.ReleaseProbe()
			return ctx.Err()
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var frame struct {
			AudioBase64    string       `json:"audio_base64"`
			WordTimestamps []WordTiming `json:"word_timestamps"`
		}
		if err := json.Unmarshal([]byte(line), &frame); err != nil {
			continue
		}
		var pcm []byte
		if frame.AudioBase64 != "" {
			decoded, dErr := base64.StdEncoding.DecodeString(frame.AudioBase64)
			if dErr == nil && len(decoded) > 0 {
				ScalePCM16LEInPlace(decoded, c.gain)
				pcm = decoded
			}
		}
		if len(pcm) == 0 && len(frame.WordTimestamps) == 0 {
			continue
		}
		emitted = true
		if err := onChunk(StreamChunk{
			Data:           pcm,
			MimeType:       MimeTypeStreamPCM,
			WordTimestamps: frame.WordTimestamps,
		}); err != nil {
			c.breaker.ReleaseProbe()
			return err
		}
	}
	if err := scanner.Err(); err != nil {
		if ctx.Err() != nil {
			c.breaker.ReleaseProbe()
			return ctx.Err()
		}
		// 单句已出声中途出错绝不回落混声，直接记故障上抛
		c.breaker.Failure(time.Now().UTC())
		return fmt.Errorf("breeze stream read (emitted=%v): %w", emitted, err)
	}
	if !emitted {
		c.breaker.Failure(time.Now().UTC())
		return fmt.Errorf("breeze stream produced empty audio")
	}
	c.breaker.Success()
	return nil
}

// SynthesizeStream 实现 Synthesizer 流式通道签名。
func (c *BreezeClient) SynthesizeStream(ctx context.Context, text string, opts VoiceOpts) (<-chan []byte, error) {
	if c == nil || c.apiKey == "" {
		return nil, ErrNotConfigured
	}
	ch := make(chan []byte, 8)
	go func() {
		defer close(ch)
		_ = c.SynthesizeStreamDetailed(ctx, text, opts, func(chunk StreamChunk) error {
			if len(chunk.Data) == 0 {
				return nil
			}
			select {
			case ch <- chunk.Data:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
	}()
	return ch, nil
}

// SupportsSentenceStreaming 表明 BreezeBlue 24kHz 流式引擎支持首句抢跑+逐句流式下发。
func (c *BreezeClient) SupportsSentenceStreaming() bool {
	return c != nil && c.apiKey != ""
}

// Synthesize 实现 Synthesizer 整段合成：聚合流式 24kHz PCM16 并封装标准 WAV 头，
// 同时完整保留原生 word_timestamps 供 Live2D lipsync-text.js 消费。
func (c *BreezeClient) Synthesize(ctx context.Context, text string, opts VoiceOpts) (*SynthesizeResult, error) {
	var pcmBuf bytes.Buffer
	var timestamps []WordTiming
	err := c.SynthesizeStreamDetailed(ctx, text, opts, func(chunk StreamChunk) error {
		if len(chunk.Data) > 0 {
			pcmBuf.Write(chunk.Data)
		}
		if len(chunk.WordTimestamps) > 0 {
			timestamps = append(timestamps, chunk.WordTimestamps...)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	wav := WrapPCM16ToWAV(pcmBuf.Bytes(), 24000, 1)
	return &SynthesizeResult{
		AudioData:      wav,
		MimeType:       "audio/wav",
		WordTimestamps: timestamps,
	}, nil
}

// WrapPCM16ToWAV 给裸 PCM16 LE 字节添加标准 44 字节 RIFF/WAVE 头。
func WrapPCM16ToWAV(pcm []byte, sampleRate, channels int) []byte {
	dataLen := uint32(len(pcm))
	byteRate := uint32(sampleRate * channels * 2)
	blockAlign := uint16(channels * 2)
	var buf bytes.Buffer
	buf.Grow(44 + len(pcm))
	buf.WriteString("RIFF")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(36)+dataLen)
	buf.WriteString("WAVEfmt ")
	_ = binary.Write(&buf, binary.LittleEndian, uint32(16))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))
	_ = binary.Write(&buf, binary.LittleEndian, uint16(channels))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(sampleRate))
	_ = binary.Write(&buf, binary.LittleEndian, byteRate)
	_ = binary.Write(&buf, binary.LittleEndian, blockAlign)
	_ = binary.Write(&buf, binary.LittleEndian, uint16(16))
	buf.WriteString("data")
	_ = binary.Write(&buf, binary.LittleEndian, dataLen)
	buf.Write(pcm)
	return buf.Bytes()
}
