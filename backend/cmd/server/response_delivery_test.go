package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"qiuqiu/internal/companion"
	"qiuqiu/internal/conversation"
	"qiuqiu/internal/matchstate"
	"qiuqiu/internal/relationship"
	"qiuqiu/internal/tts"

	"github.com/gorilla/websocket"
)

func TestWebsocketResponseSinkWritesReplyMetadataAndAudioFrames(t *testing.T) {
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	serverDone := make(chan error, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		connection, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			serverDone <- err
			return
		}
		defer connection.Close()
		writer := &wsWriter{conn: connection}
		tracker := newReplyDeliveryTracker()
		service := conversation.NewResponseDeliveryService(
			websocketResponseSink{writer: writer},
			responseSynthesizerForTest{},
			tracker,
			nil,
		)
		request := conversation.ResponseDeliveryRequest{
			Reply:  "进球了！",
			Trace:  companion.Trace{ID: "trace-ws", UserID: "user-ws", MatchID: "match-ws"},
			Source: "match_reaction", EventID: "event-ws", DeliveryKey: "goal:ws", Critical: true, TTL: time.Minute,
		}
		_, err = service.Deliver(context.Background(), request, nil)
		if err == nil {
			_, err = service.Deliver(context.Background(), request, nil)
		}
		serverDone <- err
	}))
	defer server.Close()

	url := "ws" + strings.TrimPrefix(server.URL, "http")
	connection, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatalf("dial websocket: %v", err)
	}
	defer connection.Close()

	messageType, payload, err := connection.ReadMessage()
	if err != nil || messageType != websocket.TextMessage {
		t.Fatalf("read reply frame: type=%d err=%v", messageType, err)
	}
	var reply map[string]interface{}
	if err := json.Unmarshal(payload, &reply); err != nil {
		t.Fatalf("decode reply: %v", err)
	}
	data, _ := reply["data"].(map[string]interface{})
	if reply["event"] != "qiuqiu_reply" || data["traceId"] != "trace-ws" || data["deliveryKey"] != "goal:ws" {
		t.Fatalf("unexpected reply frame: %v", reply)
	}

	messageType, payload, err = connection.ReadMessage()
	if err != nil || messageType != websocket.TextMessage {
		t.Fatalf("read audio metadata: type=%d err=%v", messageType, err)
	}
	var metadata map[string]interface{}
	if err := json.Unmarshal(payload, &metadata); err != nil {
		t.Fatalf("decode audio metadata: %v", err)
	}
	if metadata["type"] != "voice_audio" || metadata["traceId"] != "trace-ws" || metadata["deliveryKey"] != "goal:ws" {
		t.Fatalf("unexpected audio metadata: %v", metadata)
	}
	messageType, payload, err = connection.ReadMessage()
	if err != nil || messageType != websocket.BinaryMessage || string(payload) != "audio" {
		t.Fatalf("read audio frame: type=%d payload=%q err=%v", messageType, payload, err)
	}
	if err := <-serverDone; err != nil {
		t.Fatalf("server delivery: %v", err)
	}
	connection.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
	if _, _, err := connection.ReadMessage(); err == nil {
		t.Fatal("duplicate delivery emitted an extra websocket frame")
	}
}

func TestWebsocketReconnectRecoversCriticalTextUntilAcknowledged(t *testing.T) {
	now := time.Now().UTC()
	ledger := conversation.NewMemoryDeliveryLedger()
	_, err := ledger.Plan(conversation.DeliveryRecord{
		Key: "trace-recover", TraceID: "trace-recover", UserID: "user-recover", MatchID: "match-recover",
		DeliveryKey: "goal:recover", State: conversation.DeliveryPlanned, Critical: true,
		ExpiresAt: now.Add(time.Minute), UpdatedAt: now,
	})
	if err != nil {
		t.Fatalf("plan recovery: %v", err)
	}
	if _, err := ledger.Transition("trace-recover", conversation.DeliveryTextDelivered, now); err != nil {
		t.Fatalf("deliver recovery text: %v", err)
	}
	session := conversation.NewWatchSession(context.Background(), "user-recover", "match-recover", conversation.Config{}, ledger)
	defer session.Close()
	reader := recoveryTraceReader{trace: companion.Trace{
		ID: "trace-recover", UserID: "user-recover", MatchID: "match-recover", Output: "关键进球仍需展示。",
	}}
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		connection, upgradeErr := upgrader.Upgrade(w, r, nil)
		if upgradeErr != nil {
			return
		}
		defer connection.Close()
		recoverPendingDeliveries(context.Background(), &wsWriter{conn: connection}, session, reader, "user-recover", "match-recover")
	}))
	defer server.Close()
	url := "ws" + strings.TrimPrefix(server.URL, "http")

	first, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatalf("dial first connection: %v", err)
	}
	_, payload, err := first.ReadMessage()
	first.Close()
	if err != nil {
		t.Fatalf("read recovered reply: %v", err)
	}
	var recovered map[string]interface{}
	if err := json.Unmarshal(payload, &recovered); err != nil {
		t.Fatalf("decode recovered reply: %v", err)
	}
	data, _ := recovered["data"].(map[string]interface{})
	if data["traceId"] != "trace-recover" || data["source"] != "recovered_delivery" || data["deliveryKey"] != "goal:recover" {
		t.Fatalf("unexpected recovered reply: %v", recovered)
	}

	if _, err := ledger.AcknowledgeText("trace-recover", now.Add(time.Second)); err != nil {
		t.Fatalf("acknowledge text: %v", err)
	}
	second, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatalf("dial second connection: %v", err)
	}
	defer second.Close()
	second.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
	if _, _, err := second.ReadMessage(); err == nil {
		t.Fatal("acknowledged text was recovered again")
	}
}

type recoveryTraceReader struct{ trace companion.Trace }

func (reader recoveryTraceReader) ListTraces(context.Context, string, int) ([]companion.Trace, error) {
	return []companion.Trace{reader.trace}, nil
}

func (reader recoveryTraceReader) GetTrace(_ context.Context, matchID, traceID string) (companion.Trace, error) {
	if reader.trace.MatchID != matchID || reader.trace.ID != traceID {
		return companion.Trace{}, companion.ErrTraceNotFound
	}
	return reader.trace, nil
}

type responseSynthesizerForTest struct{}

func (responseSynthesizerForTest) SynthesizeResponse(context.Context, string, relationship.PresentationPlan) (conversation.SynthesizedAudio, error) {
	return conversation.SynthesizedAudio{Data: []byte("audio"), MIME: "audio/mpeg"}, nil
}

type responseStreamingSynthesizerForTest struct{}

func (responseStreamingSynthesizerForTest) Synthesize(context.Context, string, string) (*tts.SynthesizeResult, error) {
	return &tts.SynthesizeResult{AudioData: []byte("audio"), MimeType: "audio/mpeg"}, nil
}

func (responseStreamingSynthesizerForTest) SynthesizeResponse(context.Context, string, relationship.PresentationPlan) (conversation.SynthesizedAudio, error) {
	return conversation.SynthesizedAudio{Data: []byte("audio"), MIME: "audio/mpeg"}, nil
}

func (responseStreamingSynthesizerForTest) SynthesizeStream(_ context.Context, text, _ string) (<-chan tts.StreamChunk, error) {
	ch := make(chan tts.StreamChunk, 3)
	chunkAudio := make([]byte, 960)
	for index := 0; index < len(chunkAudio); index += 2 {
		chunkAudio[index] = 0x00
		chunkAudio[index+1] = 0x10
	}
	ch <- tts.StreamChunk{Audio: append([]byte(nil), chunkAudio...), WordTimestamps: []tts.WordTimestamp{{Index: 0, Word: text, Start: 0, End: 0.02}}}
	ch <- tts.StreamChunk{Audio: append([]byte(nil), chunkAudio...)}
	ch <- tts.StreamChunk{Done: true}
	close(ch)
	return ch, nil
}

func TestWebsocketStreamingProtocolWritesOrderedFramesAndPersistsVoiceTelemetry(t *testing.T) {
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	serverDone := make(chan error, 1)
	traceResult := make(chan companion.Trace, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		connection, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			serverDone <- err
			return
		}
		defer connection.Close()
		storeTools := companion.NewStoreMemoryTools(matchstate.NewStore())
		agent := companion.NewAgent(storeTools)
		trace := companion.Trace{ID: "trace-stream-ws", UserID: "user-stream-ws", MatchID: "match-stream-ws"}
		if err := storeTools.WriteTrace(context.Background(), trace); err != nil {
			serverDone <- err
			return
		}
		writer := &wsWriter{conn: connection}
		tracker := newReplyDeliveryTracker()
		service := newResponseDeliveryService(writer, agent, responseStreamingSynthesizerForTest{}, tracker, true)
		request := conversation.ResponseDeliveryRequest{
			Reply:  "球进了！",
			Trace:  trace,
			Source: "match_reaction", EventID: "event-stream-ws", DeliveryKey: "goal:stream-ws", Critical: true, TTL: time.Minute,
		}
		_, err = service.Deliver(context.Background(), request, nil)
		stored, getErr := storeTools.GetTrace(context.Background(), "match-stream-ws", "trace-stream-ws")
		if err == nil {
			err = getErr
		}
		traceResult <- stored
		serverDone <- err
	}))
	defer server.Close()

	url := "ws" + strings.TrimPrefix(server.URL, "http")
	connection, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatalf("dial websocket: %v", err)
	}
	defer connection.Close()
	readJSON := func() map[string]interface{} {
		t.Helper()
		messageType, payload, readErr := connection.ReadMessage()
		if readErr != nil || messageType != websocket.TextMessage {
			t.Fatalf("read json frame: type=%d err=%v payload=%q", messageType, readErr, payload)
		}
		var decoded map[string]interface{}
		if decodeErr := json.Unmarshal(payload, &decoded); decodeErr != nil {
			t.Fatalf("decode frame: %v payload=%q", decodeErr, payload)
		}
		return decoded
	}

	reply := readJSON()
	if reply["event"] != "qiuqiu_reply" {
		t.Fatalf("first frame should be qiuqiu_reply: %v", reply)
	}
	start := readJSON()
	if start["type"] != "voice_stream_start" || start["traceId"] != "trace-stream-ws" || start["sampleRate"] != float64(24000) || start["encoding"] != "pcm16le" {
		t.Fatalf("voice_stream_start = %v", start)
	}
	for index := 0; index < 2; index++ {
		meta := readJSON()
		if meta["type"] != "voice_audio_chunk" || meta["traceId"] != "trace-stream-ws" || meta["segmentIndex"] != float64(0) || meta["chunkIndex"] != float64(index) {
			t.Fatalf("voice_audio_chunk metadata %d = %v", index, meta)
		}
		if _, ok := meta["startMs"]; !ok {
			t.Fatalf("chunk %d missing startMs: %v", index, meta)
		}
		if meta["finalChunk"] != (index == 1) {
			t.Fatalf("chunk %d finalChunk = %v", index, meta["finalChunk"])
		}
		if meta["lipsync"] == nil || meta["durationMs"] == nil {
			t.Fatalf("chunk %d missing lipsync/durationMs: %v", index, meta)
		}
		messageType, payload, readErr := connection.ReadMessage()
		if readErr != nil || messageType != websocket.BinaryMessage || len(payload) == 0 {
			t.Fatalf("chunk %d binary frame: type=%d len=%d err=%v", index, messageType, len(payload), readErr)
		}
	}
	end := readJSON()
	if end["type"] != "voice_stream_end" || end["segments"] != float64(1) || end["totalBytes"] != float64(1920) {
		t.Fatalf("voice_stream_end = %v", end)
	}
	if err := <-serverDone; err != nil {
		t.Fatalf("server delivery: %v", err)
	}
	stored := <-traceResult
	if stored.Voice == nil || stored.Voice.TTSProvider != "breeze" || !stored.Voice.TTSStreaming || stored.Voice.TTSChunkCount != 2 || stored.Voice.LipsyncFrames != 2 || stored.Voice.TTSByteCount != 1920 || stored.Voice.TTSStatus != "ok" {
		t.Fatalf("stored voice telemetry = %+v", stored.Voice)
	}
}
