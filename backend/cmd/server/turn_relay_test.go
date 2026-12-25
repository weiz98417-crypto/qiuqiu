package main

// 轮次检测转发腿的单测（voice-turn-detection 决策 c）：对齐
// voice_latency_test 的真实 WS 风格——turn_query 上行走 readMessages 的
// 真实 case 分发，下行用确定性 fake sidecar（httptest）回填。覆盖成功、
// 未配置/失败/超时/饱和的 null 降级与 queryId 原样关联；并发逆序回包
// 仍需保留各自 ID，旧客户端不传 queryId 时维持旧消息形状。

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"qiuqiu/internal/auth"

	"github.com/gorilla/websocket"
)

// startTurnWSConnection 起一条真实 WS 连接并装配最小可用的
// watchConnection；下行帧由测试自己读（不装排空协程），返回连接与读帧函数。
func startTurnWSConnection(t *testing.T, deps watchDeps) (*watchConnection, *websocket.Conn, func()) {
	t.Helper()
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	serverConnCh := make(chan *websocket.Conn, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		serverConnCh <- conn
		<-r.Context().Done()
		_ = conn.Close()
	}))
	t.Cleanup(server.Close)

	clientConn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatalf("dial websocket: %v", err)
	}
	t.Cleanup(func() { _ = clientConn.Close() })

	var serverConn *websocket.Conn
	select {
	case serverConn = <-serverConnCh:
	case <-time.After(5 * time.Second):
		t.Fatal("server websocket upgrade timed out")
	}

	connection := newWatchConnection(deps, serverConn, auth.Claims{Subject: "user-turn"})
	connection.matchID = "match-turn"
	// connectionCancel 供 readMessages 的 defer 调用（nil 函数会在连接
	// 拆除时 panic，对齐 voice_latency_test 的装配）。
	ctx, cancel := context.WithCancel(context.Background())
	connection.connectionCtx = ctx
	connection.connectionCancel = cancel
	go connection.readMessages()
	cleanup := func() {
		cancel()
		_ = clientConn.Close()
	}
	t.Cleanup(cleanup)
	return connection, clientConn, cleanup
}

// readDownlink 带超时读一条下行 JSON 消息。
func readDownlink(t *testing.T, conn *websocket.Conn) map[string]interface{} {
	t.Helper()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	defer func() { _ = conn.SetReadDeadline(time.Time{}) }()
	var message map[string]interface{}
	if err := conn.ReadJSON(&message); err != nil {
		t.Fatalf("read downlink message: %v", err)
	}
	return message
}

// waitForDownlink 持续读下行直到出现指定 type 的消息（转发在协程里，
// 前面可能插着别的帧）。
func waitForDownlink(t *testing.T, conn *websocket.Conn, messageType string) map[string]interface{} {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		message := readDownlink(t, conn)
		if message["type"] == messageType {
			return message
		}
	}
	t.Fatalf("downlink message %q did not arrive within deadline", messageType)
	return nil
}

// fakeTurnSidecar 起一个确定性 fake sidecar：按返回码/响应体计数回包。
func fakeTurnSidecar(t *testing.T, status int, body string) (*httptest.Server, *atomic.Int64) {
	t.Helper()
	var calls atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return server, &calls
}

func TestTurnQueryUnconfiguredRepliesNull(t *testing.T) {
	// QIUQIU_TURN_SIDECAR_URL 留空（Enabled=false）：model 插槽整体降级，
	// turn_query 仍必须回 turn_result{isComplete:null}——客户端插槽收到
	// null 下探静默档，降级链闭环。
	_, clientConn, cleanup := startTurnWSConnection(t, watchDeps{
		turnSidecar: newTurnSidecarClient("", 0),
	})
	defer cleanup()

	if err := clientConn.WriteJSON(map[string]interface{}{
		"type":        "turn_query",
		"utteranceId": "utt-turn-1",
		"queryId":     "query-unconfigured",
		"text":        "我觉得裁判这次吹得",
	}); err != nil {
		t.Fatalf("write turn_query: %v", err)
	}
	result := waitForDownlink(t, clientConn, "turn_result")
	if result["utteranceId"] != "utt-turn-1" {
		t.Fatalf("turn_result utteranceId = %v, want utt-turn-1", result["utteranceId"])
	}
	if result["queryId"] != "query-unconfigured" {
		t.Fatalf("turn_result queryId = %v, want query-unconfigured", result["queryId"])
	}
	isComplete, exists := result["isComplete"]
	if exists && isComplete != nil {
		t.Fatalf("unconfigured sidecar must reply isComplete:null, got %v", isComplete)
	}
	if _, hasProbability := result["probability"]; hasProbability {
		t.Fatalf("unconfigured sidecar must not carry probability: %v", result)
	}
}

func TestTurnQueryForwardsSidecarVerdict(t *testing.T) {
	// fake sidecar 正常应答：turn_result 透传结论与概率。
	sidecar, calls := fakeTurnSidecar(t, http.StatusOK, `{"probability":0.3555,"isComplete":true}`)
	_, clientConn, cleanup := startTurnWSConnection(t, watchDeps{
		turnSidecar: newTurnSidecarClient(sidecar.URL, 0),
	})
	defer cleanup()

	if err := clientConn.WriteJSON(map[string]interface{}{
		"type":        "turn_query",
		"utteranceId": "utt-turn-2",
		"queryId":     " query-success ",
		"text":        "我觉得裁判这次吹得没问题",
	}); err != nil {
		t.Fatalf("write turn_query: %v", err)
	}
	result := waitForDownlink(t, clientConn, "turn_result")
	if result["utteranceId"] != "utt-turn-2" {
		t.Fatalf("turn_result utteranceId = %v, want utt-turn-2", result["utteranceId"])
	}
	if result["queryId"] != " query-success " {
		t.Fatalf("turn_result must preserve queryId verbatim, got %v", result["queryId"])
	}
	if result["isComplete"] != true {
		t.Fatalf("turn_result isComplete = %v, want true", result["isComplete"])
	}
	if probability, ok := result["probability"].(float64); !ok || probability != 0.3555 {
		t.Fatalf("turn_result probability = %v, want 0.3555", result["probability"])
	}
	waitForReplication(t, func() bool { return calls.Load() == 1 })
}

func TestTurnQuerySidecarFailureRepliesNull(t *testing.T) {
	// sidecar 500：转发失败同样回 isComplete:null，不重试不报错风暴。
	sidecar, calls := fakeTurnSidecar(t, http.StatusInternalServerError, `{}`)
	_, clientConn, cleanup := startTurnWSConnection(t, watchDeps{
		turnSidecar: newTurnSidecarClient(sidecar.URL, 0),
	})
	defer cleanup()

	if err := clientConn.WriteJSON(map[string]interface{}{
		"type":        "turn_query",
		"utteranceId": "utt-turn-3",
		"queryId":     "query-failure",
		"text":        "下半场刚开始",
	}); err != nil {
		t.Fatalf("write turn_query: %v", err)
	}
	result := waitForDownlink(t, clientConn, "turn_result")
	if result["queryId"] != "query-failure" {
		t.Fatalf("turn_result queryId = %v, want query-failure", result["queryId"])
	}
	if isComplete, exists := result["isComplete"]; exists && isComplete != nil {
		t.Fatalf("failed sidecar must reply isComplete:null, got %v", isComplete)
	}
	waitForReplication(t, func() bool { return calls.Load() == 1 })
}

func TestTurnQuerySaturatedRepliesNullWithQueryID(t *testing.T) {
	sidecar, calls := fakeTurnSidecar(t, http.StatusOK, `{"probability":0.8,"isComplete":true}`)
	connection, clientConn, cleanup := startTurnWSConnection(t, watchDeps{
		turnSidecar: newTurnSidecarClient(sidecar.URL, 0),
	})
	defer cleanup()
	for range cap(connection.turnInFlight) {
		connection.turnInFlight <- struct{}{}
	}
	defer func() {
		for len(connection.turnInFlight) > 0 {
			<-connection.turnInFlight
		}
	}()
	if err := clientConn.WriteJSON(map[string]interface{}{
		"type": "turn_query", "utteranceId": "utt-saturated", "queryId": "query-saturated", "text": "好球",
	}); err != nil {
		t.Fatalf("write turn_query: %v", err)
	}
	result := waitForDownlink(t, clientConn, "turn_result")
	if result["queryId"] != "query-saturated" || result["isComplete"] != nil {
		t.Fatalf("saturated relay must return matching queryId and null: %v", result)
	}
	if calls.Load() != 0 {
		t.Fatalf("saturated relay called sidecar %d times", calls.Load())
	}
}

func TestTurnQueryTimeoutRepliesNullWithQueryID(t *testing.T) {
	var calls atomic.Int64
	sidecar := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		select {
		case <-r.Context().Done():
		case <-time.After(time.Second):
		}
	}))
	defer sidecar.Close()
	_, clientConn, cleanup := startTurnWSConnection(t, watchDeps{
		turnSidecar: newTurnSidecarClient(sidecar.URL, 25*time.Millisecond),
	})
	defer cleanup()
	if err := clientConn.WriteJSON(map[string]interface{}{
		"type": "turn_query", "utteranceId": "utt-timeout", "queryId": "query-timeout", "text": "好球",
	}); err != nil {
		t.Fatalf("write turn_query: %v", err)
	}
	result := waitForDownlink(t, clientConn, "turn_result")
	if result["queryId"] != "query-timeout" || result["isComplete"] != nil {
		t.Fatalf("timeout must return matching queryId and null: %v", result)
	}
	if calls.Load() != 1 {
		t.Fatalf("sidecar calls = %d, want 1", calls.Load())
	}
}

func TestTurnQueryLegacyClientKeepsLegacyResponseShape(t *testing.T) {
	_, clientConn, cleanup := startTurnWSConnection(t, watchDeps{
		turnSidecar: newTurnSidecarClient("", 0),
	})
	defer cleanup()
	if err := clientConn.WriteJSON(map[string]interface{}{
		"type": "turn_query", "utteranceId": "utt-legacy", "text": "好球",
	}); err != nil {
		t.Fatalf("write turn_query: %v", err)
	}
	result := waitForDownlink(t, clientConn, "turn_result")
	if _, exists := result["queryId"]; exists {
		t.Fatalf("legacy response must omit queryId: %v", result)
	}
	if result["utteranceId"] != "utt-legacy" || result["isComplete"] != nil {
		t.Fatalf("legacy response changed: %v", result)
	}
}

func TestTurnQueryOutOfOrderResultsKeepTheirQueryIDs(t *testing.T) {
	firstStarted := make(chan struct{}, 1)
	releaseFirst := make(chan struct{}, 1)
	defer close(releaseFirst)
	sidecar := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Text string `json:"text"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if payload.Text == "旧文本" {
			firstStarted <- struct{}{}
			select {
			case <-releaseFirst:
			case <-r.Context().Done():
				return
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"probability": 0.8, "isComplete": payload.Text == "旧文本",
		})
	}))
	defer sidecar.Close()
	_, clientConn, cleanup := startTurnWSConnection(t, watchDeps{
		turnSidecar: newTurnSidecarClient(sidecar.URL, 0),
	})
	defer cleanup()
	if err := clientConn.WriteJSON(map[string]interface{}{
		"type": "turn_query", "utteranceId": "utt-requery", "queryId": "query-old", "text": "旧文本",
	}); err != nil {
		t.Fatalf("write first turn_query: %v", err)
	}
	select {
	case <-firstStarted:
	case <-time.After(time.Second):
		t.Fatal("first query did not reach sidecar")
	}
	if err := clientConn.WriteJSON(map[string]interface{}{
		"type": "turn_query", "utteranceId": "utt-requery", "queryId": "query-current", "text": "新文本",
	}); err != nil {
		t.Fatalf("write second turn_query: %v", err)
	}
	current := waitForDownlink(t, clientConn, "turn_result")
	if current["queryId"] != "query-current" || current["isComplete"] != false {
		t.Fatalf("second query lost its identity: %v", current)
	}
	releaseFirst <- struct{}{}
	old := waitForDownlink(t, clientConn, "turn_result")
	if old["queryId"] != "query-old" || old["isComplete"] != true {
		t.Fatalf("late first query lost its identity: %v", old)
	}
}

func TestTurnQueryMissingUtteranceIDIsDropped(t *testing.T) {
	// utteranceId 缺失：坏消息直接丢弃，不回包（客户端超时路径自会兜底）。
	_, clientConn, cleanup := startTurnWSConnection(t, watchDeps{
		turnSidecar: newTurnSidecarClient("", 0),
	})
	defer cleanup()

	if err := clientConn.WriteJSON(map[string]interface{}{
		"type": "turn_query",
		"text": "没有 utteranceId 的查询",
	}); err != nil {
		t.Fatalf("write turn_query: %v", err)
	}
	_ = clientConn.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
	var message map[string]interface{}
	if err := clientConn.ReadJSON(&message); err == nil {
		t.Fatalf("missing utteranceId must not be answered, got %v", message)
	}
}
