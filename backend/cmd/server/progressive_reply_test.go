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

	"github.com/gorilla/websocket"
)

type serverStreamingRealizer struct {
	chunks []string
}

func (realizer *serverStreamingRealizer) Realize(context.Context, companion.RealizationRequest) (companion.RealizedTurn, error) {
	return companion.RealizedTurn{Text: strings.Join(realizer.chunks, "")}, nil
}

func (realizer *serverStreamingRealizer) RealizeStream(_ context.Context, _ companion.RealizationRequest, emit func(string) error) (companion.RealizedTurn, error) {
	var text strings.Builder
	for _, chunk := range realizer.chunks {
		text.WriteString(chunk)
		if err := emit(chunk); err != nil {
			return companion.RealizedTurn{}, err
		}
	}
	return companion.RealizedTurn{Text: strings.TrimSpace(text.String())}, nil
}

type collectedWSFrame struct {
	kind     int
	message  map[string]interface{}
	binary   []byte
}

func readProgressiveWSTestFrames(t *testing.T, connection *websocket.Conn, until func(messages []map[string]interface{}) bool) ([]map[string]interface{}, []collectedWSFrame) {
	t.Helper()
	var messages []map[string]interface{}
	var frames []collectedWSFrame
	connection.SetReadDeadline(time.Now().Add(3 * time.Second))
	for {
		messageType, payload, err := connection.ReadMessage()
		if err != nil {
			break
		}
		frames = append(frames, collectedWSFrame{kind: messageType, binary: payload})
		if messageType == websocket.TextMessage {
			var decoded map[string]interface{}
			if err := json.Unmarshal(payload, &decoded); err != nil {
				t.Fatalf("decode text frame: %v payload=%q", err, payload)
			}
			messages = append(messages, decoded)
			if until != nil && until(messages) {
				break
			}
		}
	}
	return messages, frames
}

func runProgressiveTurnWSServer(t *testing.T, chunks []string) (*httptest.Server, chan error) {
	t.Helper()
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
		storeTools := companion.NewStoreMemoryTools(matchstate.NewStore())
		agent := companion.NewAgent(storeTools).
			WithDirector(relationship.NewDirector(relationship.NewMemoryRepository())).
			WithRealizer(&serverStreamingRealizer{chunks: chunks}, time.Second)
		tracker := newReplyDeliveryTracker()
		service := newResponseDeliveryService(writer, agent, responseStreamingSynthesizerForTest{}, tracker, true)
		progressive := newProgressiveTurnDelivery(r.Context(), service, "user-1", "match-1", "conversation", "", "")
		response, err := agent.HandleMessage(r.Context(), companion.MessageRequest{
			SignalID: "progressive-ws-1", MatchID: "match-1", UserID: "user-1", Text: "在吗",
			Now:   time.Date(2026, 12, 17, 20, 0, 0, 0, time.UTC),
			Stream: progressive.hooks(),
		})
		if err == nil && progressive.HasRevisions() {
			if _, progressiveErr := progressive.Result(); progressiveErr != nil {
				err = progressiveErr
			}
		} else if err == nil {
			_, err = service.Deliver(r.Context(), conversation.ResponseDeliveryRequest{
				Reply: response.Reply, Trace: response.Trace, Presentation: response.Presentation,
				Source: "conversation", DeliveryKey: response.Trace.ID, TTL: 30 * time.Second,
			}, nil)
		}
		progressive.Discard()
		serverDone <- err
	}))
	return server, serverDone
}

func TestWebsocketProgressiveReplyStreamsRevisionsAndAudio(t *testing.T) {
	server, serverDone := runProgressiveTurnWSServer(t, []string{"行，", "陪你看着。"})
	defer server.Close()
	connection, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer connection.Close()
	messages, frames := readProgressiveWSTestFrames(t, connection, func(messages []map[string]interface{}) bool {
		replies := 0
		ends := 0
		for _, message := range messages {
			if message["event"] == "qiuqiu_reply" {
				replies++
			}
			if message["type"] == "voice_stream_end" {
				ends++
			}
		}
		return replies >= 2 && ends >= 1
	})
	if err := <-serverDone; err != nil {
		t.Fatalf("server turn: %v", err)
	}
	var revisions []int
	var finalText string
	sawStart, sawEnd := false, false
	for _, message := range messages {
		if message["event"] == "qiuqiu_reply" {
			data, _ := message["data"].(map[string]interface{})
			rev, _ := data["revision"].(float64)
			revisions = append(revisions, int(rev))
			if data["final"] == true {
				finalText, _ = data["text"].(string)
			}
			if data["streaming"] != true {
				t.Fatalf("reply not marked streaming: %v", data)
			}
		}
		if message["type"] == "voice_stream_start" {
			sawStart = true
			if message["sampleRate"] != float64(24000) || message["encoding"] != "pcm16le" {
				t.Fatalf("stream start metadata = %v", message)
			}
		}
		if message["type"] == "voice_stream_end" {
			sawEnd = true
			if message["status"] != "completed" {
				t.Fatalf("stream end = %v", message)
			}
		}
	}
	if len(revisions) != 2 || revisions[0] != 1 || revisions[1] != 2 || finalText != "行，陪你看着。" {
		t.Fatalf("revisions=%v finalText=%q messages=%v", revisions, finalText, messages)
	}
	if !sawStart || !sawEnd {
		t.Fatalf("stream frames missing start=%v end=%v", sawStart, sawEnd)
	}
	binaryCount := 0
	for index, frame := range frames {
		if frame.kind == websocket.BinaryMessage {
			binaryCount++
			if index == 0 || frames[index-1].kind != websocket.TextMessage {
				t.Fatalf("binary frame %d not preceded by metadata", index)
			}
		}
	}
	if binaryCount == 0 {
		t.Fatal("no binary PCM frames received")
	}
}

func TestWebsocketProgressiveValidationFallbackReplacesFinalRevision(t *testing.T) {
	server, serverDone := runProgressiveTurnWSServer(t, []string{"嗯，接着看。", "主人，我在。"})
	defer server.Close()
	connection, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer connection.Close()
	messages, _ := readProgressiveWSTestFrames(t, connection, func(messages []map[string]interface{}) bool {
		replies := 0
		for _, message := range messages {
			if message["event"] == "qiuqiu_reply" {
				replies++
			}
		}
		return replies >= 2
	})
	if err := <-serverDone; err != nil {
		t.Fatalf("server turn (fallback should not be a hard error): %v", err)
	}
	var finalData map[string]interface{}
	revisions := []int{}
	for _, message := range messages {
		if message["event"] != "qiuqiu_reply" {
			continue
		}
		data, _ := message["data"].(map[string]interface{})
		rev, _ := data["revision"].(float64)
		revisions = append(revisions, int(rev))
		if data["final"] == true {
			finalData = data
		}
	}
	if len(revisions) != 2 || revisions[0] != 1 || revisions[1] != 2 {
		t.Fatalf("revisions = %v messages=%v", revisions, messages)
	}
	if finalData == nil || finalData["fallback"] != true {
		t.Fatalf("final fallback revision missing: %v", finalData)
	}
	text, _ := finalData["text"].(string)
	if text == "" || strings.Contains(text, "主人") || text == "嗯，接着看。主人，我在。" {
		t.Fatalf("fallback text = %q", text)
	}
}
