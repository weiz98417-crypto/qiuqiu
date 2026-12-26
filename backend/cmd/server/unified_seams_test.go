package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"qiuqiu/internal/companion"
	"qiuqiu/internal/config"
	"qiuqiu/internal/conversation"
	"qiuqiu/internal/journal"
	"qiuqiu/internal/matchstate"
	"qiuqiu/internal/operatorauth"
	"qiuqiu/internal/operatorwrite"
	"qiuqiu/internal/relationship"
	"qiuqiu/internal/tts"
	"qiuqiu/internal/ttssupply"

	"github.com/gorilla/websocket"
)

type streamingWordSynthForTest struct {
	receivedTexts []string
}

func (s *streamingWordSynthForTest) SupportsSentenceStreaming() bool { return true }

func (s *streamingWordSynthForTest) SynthesizeResponse(_ context.Context, text string, _ relationship.PresentationPlan, _ []relationship.CommunicationAct) (conversation.SynthesizedAudio, error) {
	s.receivedTexts = append(s.receivedTexts, text)
	return conversation.SynthesizedAudio{
		Data: []byte("WAV-" + text),
		MIME: "audio/wav",
		WordTimestamps: []tts.WordTiming{
			{Index: 0, Word: "这球", Start: 0.0, End: 0.2},
			{Index: 1, Word: "漂亮", Start: 0.2, End: 0.45},
		},
	}, nil
}

func TestRichSpokenTurnPipelineStripsParalinguisticAndStreamsWordTimestamps(t *testing.T) {
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	synth := &streamingWordSynthForTest{}
	serverDone := make(chan error, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			serverDone <- err
			return
		}
		defer conn.Close()
		writer := &wsWriter{conn: conn}
		service := conversation.NewResponseDeliveryService(
			websocketResponseSink{writer: writer},
			synth,
			newReplyDeliveryTracker(),
			nil,
		)
		_, err = service.Deliver(context.Background(), conversation.ResponseDeliveryRequest{
			Reply:        "<tool_call>{\"x\":1}</tool_call>[笑]这记远射简直无解太精彩了，门将毫无办法！下半场有好戏看了。",
			Trace:        companion.Trace{ID: "trace-rich", UserID: "u-1", MatchID: "lounge"},
			Presentation: relationship.PresentationPlan{Expression: "idle"},
			Source:       "user_reply",
			DeliveryKey:  "rich-1",
			TTL:          time.Minute,
		}, nil)
		serverDone <- err
	}))
	defer server.Close()

	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatalf("dial ws: %v", err)
	}
	defer conn.Close()

	// 1. 字幕帧：剥离 <tool_call> 与 [笑]，且合并 happy 表情提示
	_, payload, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("read reply: %v", err)
	}
	var replyMsg map[string]any
	_ = json.Unmarshal(payload, &replyMsg)
	data, _ := replyMsg["data"].(map[string]any)
	text, _ := data["text"].(string)
	if strings.Contains(text, "[笑]") || strings.Contains(text, "<tool_call>") || !strings.Contains(text, "这记远射") {
		t.Fatalf("unexpected subtitle text: %q", text)
	}
	pres, _ := data["presentation"].(map[string]any)
	if pres["expression"] != "happy" {
		t.Fatalf("expected expression hint 'happy' from [笑], got %v", pres["expression"])
	}

	// 2. 逐句音频帧：首句抢跑切出，带 spokenText 与 native wordTimestamps
	var audioFrames []map[string]any
	for i := 0; i < 3; i++ {
		conn.SetReadDeadline(time.Now().Add(time.Second))
		mt, raw, readErr := conn.ReadMessage()
		if readErr != nil {
			break
		}
		if mt == websocket.TextMessage {
			var meta map[string]any
			if json.Unmarshal(raw, &meta) == nil && meta["type"] == "voice_audio" {
				audioFrames = append(audioFrames, meta)
			}
		}
		// 紧随的二进制帧
		_, _, _ = conn.ReadMessage()
	}
	if err := <-serverDone; err != nil {
		t.Fatalf("deliver error: %v", err)
	}
	if len(audioFrames) < 2 {
		t.Fatalf("expected multi-sentence streaming audio frames, got %d", len(audioFrames))
	}
	if !strings.HasPrefix(synth.receivedTexts[0], "[笑]") {
		t.Fatalf("expected TTS to preserve [笑] tag for BreezeBlue, got %q", synth.receivedTexts[0])
	}
	if spoken, _ := audioFrames[0]["spokenText"].(string); spoken == "" || strings.Contains(spoken, "[笑]") {
		t.Fatalf("expected clean spokenText on audio metadata, got %v", audioFrames[0]["spokenText"])
	}
	if ts, ok := audioFrames[0]["wordTimestamps"].([]any); !ok || len(ts) != 2 {
		t.Fatalf("expected wordTimestamps forwarded on voice_audio metadata, got %v", audioFrames[0]["wordTimestamps"])
	}
	if audioFrames[1]["sentenceIndex"] != float64(1) {
		t.Fatalf("expected sentenceIndex=1 on second sentence, got %v", audioFrames[1]["sentenceIndex"])
	}
}

func TestLoungeVirtualRoomIsolationAndJournalSkip(t *testing.T) {
	store := matchstate.NewStore()
	cfg := &config.Config{Environment: "test"}

	// 1. /api/matches/lounge/state, /config, /events, /clock 全部 200 返回虚拟客厅状态
	matchHandler := handleMatchAPI(store, nil, nil, cfg, nil)
	for _, path := range []string{"/api/matches/lounge/state", "/api/matches/lounge/config", "/api/matches/lounge/events", "/api/matches/lounge/clock"} {
		rec := httptest.NewRecorder()
		matchHandler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s expected 200, got %d body=%s", path, rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), "off_match") && !strings.HasSuffix(path, "/events") {
			t.Fatalf("GET %s expected off_match lounge snapshot, got %s", path, rec.Body.String())
		}
	}

	// 2. StoreMemoryTools.Snapshot("lounge") 返回内置虚拟客厅快照
	tools := companion.NewStoreMemoryTools(store)
	snap, err := tools.Snapshot(context.Background(), matchstate.LoungeMatchID)
	if err != nil || snap.Period != "off_match" || snap.HomeTeam != "找球球聊球" {
		t.Fatalf("unexpected lounge snapshot: %+v err=%v", snap, err)
	}

	// 3. journalService 对 lounge 明确跳过，不产出比赛手记
	jSvc := newJournalService(store, nil, &journal.MemoryStore{}, nil)
	generated, err := jSvc.generatePostMatch(context.Background(), "u-1", matchstate.LoungeMatchID)
	if err != nil || generated {
		t.Fatalf("expected lounge journal skipped, generated=%v err=%v", generated, err)
	}
}

func TestMultiCloudTTSSupplyAndEncyclopediaCitationsProjection(t *testing.T) {
	breeze := tts.NewBreezeClient("breeze-key")
	mimo := tts.NewMockClient([]byte("mimo-wav"))
	supply := tts.NewSupplySwitch(breeze, nil).
		WithCloudProvider("breeze", breeze).
		WithCloudProvider("mimo", mimo)

	if supply.CloudProvider() != "breeze" || !supply.SupportsSentenceStreaming() {
		t.Fatalf("expected breeze primary cloud with sentence streaming, provider=%q", supply.CloudProvider())
	}

	cfg := &config.Config{Environment: "test", AppToken: "op-secret"}
	ops := operatorauth.NewMemoryStore()
	_, _ = ops.Seed(context.Background(), "alice", "alice-token", operatorauth.RoleDirector)
	authz := operatorAuthz{cfg: cfg, operators: ops}

	consoleHandler := handleConsoleAPI(consoleAPI{
		cfg:            cfg,
		authz:          authz,
		operators:      ops,
		writes:         operatorwrite.NewMemoryService(),
		supply:         supply,
		localProbe:     tts.NewLocalProbe(nil, time.Minute, 0),
		supplySettings: ttssupply.NewMemoryStore(),
	})

	// PATCH 手动切换云供应商至 mimo（实名运营 alice）
	patchReq := httptest.NewRequest(http.MethodPatch, "/api/console/tts-supply", bytes.NewBufferString(`{"cloudProvider":"mimo"}`))
	patchReq.Header.Set("Authorization", "Bearer alice-token")
	patchReq.Header.Set("Idempotency-Key", "idem-tts-1")
	patchRec := httptest.NewRecorder()
	consoleHandler.ServeHTTP(patchRec, patchReq)
	if patchRec.Code != http.StatusOK {
		t.Fatalf("PATCH tts-supply expected 200, got %d body=%s", patchRec.Code, patchRec.Body.String())
	}
	if supply.CloudProvider() != "mimo" || supply.SupportsSentenceStreaming() {
		t.Fatalf("expected cloud switched to mimo without sentence streaming, provider=%q", supply.CloudProvider())
	}

	// 验证审计记录落真实运营人名 alice
	audits, err := ops.RecentAudit(context.Background(), 5)
	if err != nil || len(audits) == 0 || audits[0].OperatorName != "alice" {
		t.Fatalf("expected audit attributed to alice, got %+v err=%v", audits, err)
	}

	// 验证 /api/console/encyclopedia/citations 投影 lounge 房百科引用
	tools := companion.NewStoreMemoryTools(matchstate.NewStore())
	_ = tools.WriteTrace(context.Background(), companion.Trace{
		ID:        "trace-enc-1",
		MatchID:   matchstate.LoungeMatchID,
		UserID:    "u-fan",
		Input:     "什么是越位陷阱？",
		CreatedAt: time.Now().UTC(),
		ToolCalls: []companion.ToolCall{{
			Name: "encyclopedia.search",
			Args: map[string]string{
				"rerankUsed": "true",
				"citations":  `[{"sourceKind":"doc","sourcePath":"tactics/offside.md","titlePath":"越位陷阱","score":0.92}]`,
			},
		}},
	})
	encHandler := handleEncyclopediaAPI(encyclopediaAPI{
		cfg:    cfg,
		authz:  authz,
		traces: tools,
	})
	citReq := httptest.NewRequest(http.MethodGet, "/api/console/encyclopedia/citations", nil)
	citReq.Header.Set("Authorization", "Bearer alice-token")
	citRec := httptest.NewRecorder()
	encHandler.ServeHTTP(citRec, citReq)
	if citRec.Code != http.StatusOK || !strings.Contains(citRec.Body.String(), "越位陷阱") {
		t.Fatalf("GET encyclopedia citations failed: code=%d body=%s", citRec.Code, citRec.Body.String())
	}
}
