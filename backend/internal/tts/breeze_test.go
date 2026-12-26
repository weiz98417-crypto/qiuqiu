package tts

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestBreezeStreamDeliversGainScaledPCMAndWordTimestamps(t *testing.T) {
	// 2 samples of int16(1000) -> with 2.5x gain => 2500
	rawPCM := make([]byte, 4)
	binary.LittleEndian.PutUint16(rawPCM[0:2], uint16(1000))
	binary.LittleEndian.PutUint16(rawPCM[2:4], uint16(1000))
	b64 := base64.StdEncoding.EncodeToString(rawPCM)

	var gotVoicePath string
	var gotKey string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotVoicePath = r.URL.Path + "?" + r.URL.RawQuery
		gotKey = r.Header.Get("xi-api-key")
		w.Header().Set("Content-Type", "application/x-ndjson")
		_, _ = w.Write([]byte(`{"audio_base64":"` + b64 + `","word_timestamps":[{"word":"好球","start":0.0,"end":0.35}]}` + "\n"))
	}))
	defer srv.Close()

	client := NewBreezeClient("test-breeze-key").WithBaseURL(srv.URL)
	var chunks []StreamChunk
	err := client.SynthesizeStreamDetailed(context.Background(), "好球！", VoiceOpts{}, func(ch StreamChunk) error {
		chunks = append(chunks, ch)
		return nil
	})
	if err != nil {
		t.Fatalf("SynthesizeStreamDetailed: %v", err)
	}
	if gotKey != "test-breeze-key" || !strings.Contains(gotVoicePath, DefaultBreezeVoice+"/stream/with-timestamps?output_format=pcm") {
		t.Fatalf("unexpected request key=%q path=%q", gotKey, gotVoicePath)
	}
	if len(chunks) != 1 || len(chunks[0].WordTimestamps) != 1 || chunks[0].WordTimestamps[0].Word != "好球" {
		t.Fatalf("unexpected chunks: %+v", chunks)
	}
	gotSample := int16(binary.LittleEndian.Uint16(chunks[0].Data[0:2]))
	if gotSample != 2500 {
		t.Fatalf("gain scaled sample = %d, want 2500", gotSample)
	}
	if client.UsageUnits() == 0 {
		t.Fatal("expected usage units > 0")
	}
}

func TestBreezeStreamCancelDoesNotFallbackOrTripBreaker(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cancel()
		select {
		case <-r.Context().Done():
		case <-time.After(1 * time.Second):
		}
	}))
	defer srv.Close()

	client := NewBreezeClient("k").WithBaseURL(srv.URL)
	err := client.SynthesizeStreamDetailed(ctx, "测试打断", VoiceOpts{}, nil)
	if err == nil {
		t.Fatal("expected cancel error")
	}
}

func TestSplitForStreamingTTSAndParalinguisticTags(t *testing.T) {
	parsed := ParseParalinguisticTags("[笑]这脚兜射太漂亮了，门将一点办法都没有！下半场稳了。")
	if parsed.ExpressionHint != "happy" {
		t.Fatalf("hint = %q, want happy", parsed.ExpressionHint)
	}
	if strings.Contains(parsed.DisplayText, "[笑]") {
		t.Fatalf("display text still contains tag: %q", parsed.DisplayText)
	}
	if !strings.Contains(parsed.TTSText, "[笑]") {
		t.Fatalf("tts text dropped tag: %q", parsed.TTSText)
	}

	segs := SplitForStreamingTTS("这脚远射的角度实在太刁钻了，门将扑到极限也没碰到！下半场局势完全变了。")
	if len(segs) != 3 {
		t.Fatalf("got %d segments %v, want 3 (first splits on comma >=10 runes)", len(segs), segs)
	}
}
