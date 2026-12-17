package tts

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestEvalTTSMockAndNotConfiguredFallback(t *testing.T) {
	result, err := NewMockClient([]byte("mp3")).Synthesize(context.Background(), "你好", "voice-1")
	if err != nil {
		t.Fatalf("mock Synthesize error: %v", err)
	}
	if string(result.AudioData) != "mp3" || result.MimeType != "audio/mpeg" {
		t.Fatalf("wrong mock result: %+v", result)
	}

	_, err = NewClient("").Synthesize(context.Background(), "你好", "voice-1")
	if !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("expected ErrNotConfigured, got %v", err)
	}
}

func TestBreezeTTSRequestFormatting(t *testing.T) {
	var sawKey, sawPath, sawQuery, sawText, sawModel, sawLanguage bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawKey = r.Header.Get("xi-api-key") == "breeze-key"
		sawPath = r.URL.Path == "/v1/text-to-speech/voice-1"
		sawQuery = r.URL.Query().Get("output_format") == "mp3"
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("read body: %v", err)
		}
		var payload map[string]string
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Fatalf("decode payload: %v", err)
		}
		sawText = payload["text"] == "球球回复"
		sawModel = payload["model_id"] == "breeze-tts-2"
		sawLanguage = payload["language_code"] == "zh"
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte("audio-bytes"))
	}))
	defer server.Close()

	client := NewClient("breeze-key").WithBaseURL(server.URL).WithHTTPClient(server.Client())
	result, err := client.Synthesize(context.Background(), "球球回复", "voice-1")
	if err != nil {
		t.Fatalf("Synthesize error: %v", err)
	}
	if string(result.AudioData) != "audio-bytes" || result.MimeType != "audio/mpeg" {
		t.Fatalf("wrong result: %+v", result)
	}
	if !sawKey || !sawPath || !sawQuery || !sawText || !sawModel || !sawLanguage {
		t.Fatalf("missing expected request fields key=%v path=%v query=%v text=%v model=%v language=%v", sawKey, sawPath, sawQuery, sawText, sawModel, sawLanguage)
	}
}

func TestBreezeUsesConfiguredDefaultVoiceAndLanguage(t *testing.T) {
	var path, language string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		var payload map[string]string
		_ = json.NewDecoder(r.Body).Decode(&payload)
		language = payload["language_code"]
		_, _ = w.Write([]byte("audio"))
	}))
	defer server.Close()

	client := NewClient("breeze-key").WithBaseURL(server.URL).WithHTTPClient(server.Client())
	_, err := client.SynthesizeWithInstruction(context.Background(), "这球太漂亮了！", "", "ignored instruction")
	if err != nil {
		t.Fatalf("SynthesizeWithInstruction error: %v", err)
	}
	if path != "/v1/text-to-speech/"+DefaultVoice {
		t.Fatalf("path = %q, want default voice %q", path, DefaultVoice)
	}
	if language != DefaultLanguage {
		t.Fatalf("language = %q, want %q", language, DefaultLanguage)
	}
}

func TestBreezeStreamDecodesNDJSONChunksAndTimestamps(t *testing.T) {
	pcm := []byte{1, 0, 2, 0, 3, 0, 4, 0}
	var sawPath, sawQuery, sawKey, sawText bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawPath = r.URL.Path == "/v1/text-to-speech/"+DefaultVoice+"/stream/with-timestamps"
		sawQuery = r.URL.Query().Get("output_format") == "pcm"
		sawKey = r.Header.Get("xi-api-key") == "breeze-key"
		var payload map[string]string
		_ = json.NewDecoder(r.Body).Decode(&payload)
		sawText = payload["text"] == "你好，球球" && payload["model_id"] == "breeze-tts-2"
		w.Header().Set("Content-Type", "application/x-ndjson")
		fmt.Fprintf(w, `{"audio_base64":%q,"word_timestamps":[{"index":0,"word":"你好","start":0,"end":0.2}]}`+"\n", base64.StdEncoding.EncodeToString(pcm[:4]))
		fmt.Fprintln(w, `{"audio_base64":"","word_timestamps":[{"index":1,"word":"球球","start":0.2,"end":0.4}]}`)
		fmt.Fprintf(w, `{"audio_base64":%q,"word_timestamps":[]}`+"\n", base64.StdEncoding.EncodeToString(pcm[4:]))
	}))
	defer server.Close()

	client := NewClient("breeze-key").WithBaseURL(server.URL).WithHTTPClient(server.Client())
	stream, err := client.SynthesizeStream(context.Background(), "你好，球球", "")
	if err != nil {
		t.Fatalf("SynthesizeStream error: %v", err)
	}
	var audio []byte
	var words []WordTimestamp
	sawDone := false
	for chunk := range stream {
		if chunk.Err != "" {
			t.Fatalf("stream error: %s", chunk.Err)
		}
		audio = append(audio, chunk.Audio...)
		words = append(words, chunk.WordTimestamps...)
		if chunk.Done {
			sawDone = true
		}
	}
	if !sawPath || !sawQuery || !sawKey || !sawText {
		t.Fatalf("unexpected request path=%v query=%v key=%v text=%v", sawPath, sawQuery, sawKey, sawText)
	}
	if string(audio) != string(pcm) {
		t.Fatalf("decoded audio = %v, want %v", audio, pcm)
	}
	if len(words) != 2 || words[0].Word != "你好" || words[1].Word != "球球" {
		t.Fatalf("word timestamps = %+v", words)
	}
	if !sawDone {
		t.Fatal("stream did not emit Done chunk")
	}
}

func TestBreezeStreamRetries429AndCapsConcurrencyAtTwo(t *testing.T) {
	var attempts atomic.Int32
	var inFlight atomic.Int32
	var maxInFlight atomic.Int32
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		current := inFlight.Add(1)
		defer inFlight.Add(-1)
		for {
			previous := maxInFlight.Load()
			if current <= previous || maxInFlight.CompareAndSwap(previous, current) {
				break
			}
		}
		if attempts.Add(1) == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte("rate limited"))
			return
		}
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		w.Header().Set("Content-Type", "application/x-ndjson")
		fmt.Fprintf(w, `{"audio_base64":%q,"word_timestamps":[]}`+"\n", base64.StdEncoding.EncodeToString([]byte{1, 2}))
	}))
	defer server.Close()

	client := NewClient("breeze-key").WithBaseURL(server.URL).WithHTTPClient(server.Client()).WithMaxConcurrency(2)
	streams := make([]<-chan StreamChunk, 0, 3)
	for index := 0; index < 3; index++ {
		stream, err := client.SynthesizeStream(context.Background(), fmt.Sprintf("句子%d", index), "")
		if err != nil {
			t.Fatalf("stream %d: %v", index, err)
		}
		streams = append(streams, stream)
	}
	time.Sleep(150 * time.Millisecond)
	if got := inFlight.Load(); got > 2 {
		t.Fatalf("in-flight streams = %d, want <= 2", got)
	}
	close(release)
	for index, stream := range streams {
		for chunk := range stream {
			if chunk.Err != "" {
				t.Fatalf("stream %d failed: %s", index, chunk.Err)
			}
		}
	}
	if attempts.Load() < 4 {
		t.Fatalf("expected retry on 429 plus three streams, attempts=%d", attempts.Load())
	}
	if maxInFlight.Load() > 2 {
		t.Fatalf("max in-flight streams = %d, want <= 2", maxInFlight.Load())
	}
}

func TestBreezeStreamCancellationClosesChannel(t *testing.T) {
	started := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-ndjson")
		w.(http.Flusher).Flush()
		close(started)
		<-r.Context().Done()
	}))
	defer server.Close()

	client := NewClient("breeze-key").WithBaseURL(server.URL).WithHTTPClient(server.Client())
	ctx, cancel := context.WithCancel(context.Background())
	stream, err := client.SynthesizeStream(ctx, "长句子", "")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("stream request did not start")
	}
	cancel()
	deadline := time.After(2 * time.Second)
	for {
		select {
		case _, ok := <-stream:
			if !ok {
				return
			}
		case <-deadline:
			t.Fatal("stream channel did not close after cancellation")
		}
	}
}

func TestBreezeStreamFailureModesSurfaceReasonWithoutAudio(t *testing.T) {
	cases := []struct {
		name    string
		handler http.HandlerFunc
		wantErr string
	}{
		{
			name: "5xx retry exhausted",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusBadGateway)
				_, _ = w.Write([]byte("upstream failed"))
			},
			wantErr: "tts stream error 502",
		},
		{
			name: "empty stream",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/x-ndjson")
			},
			wantErr: "tts stream returned no audio",
		},
		{
			name: "invalid ndjson",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/x-ndjson")
				_, _ = w.Write([]byte("not-json\n"))
			},
			wantErr: "tts stream decode",
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			server := httptest.NewServer(testCase.handler)
			defer server.Close()
			client := NewClient("breeze-key").WithBaseURL(server.URL).WithHTTPClient(server.Client())
			client.retryDelay = time.Millisecond
			stream, err := client.SynthesizeStream(context.Background(), "测试", "")
			if err != nil {
				t.Fatalf("SynthesizeStream: %v", err)
			}
			var gotErr string
			var audioBytes int
			for chunk := range stream {
				audioBytes += len(chunk.Audio)
				if chunk.Err != "" {
					gotErr = chunk.Err
				}
			}
			if audioBytes != 0 {
				t.Fatalf("failure emitted %d audio bytes", audioBytes)
			}
			if !strings.Contains(gotErr, testCase.wantErr) {
				t.Fatalf("error = %q, want contains %q", gotErr, testCase.wantErr)
			}
		})
	}
}

func TestCleanTextNormalizesWhitespace(t *testing.T) {
	if got := CleanText("  你好\n\n球球  "); got != "你好 球球" {
		t.Fatalf("CleanText = %q", got)
	}
	if strings.TrimSpace(CleanText(" ")) != "" {
		t.Fatal("blank text should stay blank")
	}
}
