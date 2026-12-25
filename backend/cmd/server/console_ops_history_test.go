package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"qiuqiu/internal/interaction"
)

func TestConsoleOpsHistoryRestoresRetainedEventsWithoutConversationContent(t *testing.T) {
	h := newConsoleHarness(t)
	h.seedOperators(t)
	ledger := interaction.NewMemoryLedger()
	now := time.Now().UTC()
	for _, event := range []interaction.Event{
		{ID: "older", Kind: interaction.KindSignal, UserID: "viewer", MatchID: "test", CreatedAt: now.Add(-time.Minute)},
		{ID: "newer", Kind: interaction.KindTurnPlanned, UserID: "viewer", MatchID: "test", TraceID: "trace-demo", InputText: "private question", OutputText: "private answer", CreatedAt: now},
		{ID: "expired", Kind: interaction.KindSignal, UserID: "viewer", MatchID: "test", CreatedAt: now.Add(-time.Hour), ExpiresAt: now.Add(-time.Minute)},
	} {
		if _, err := ledger.Append(context.Background(), event); err != nil {
			t.Fatal(err)
		}
	}
	api := handleConsoleAPI(consoleAPI{cfg: h.cfg, authz: newOperatorAuthz(h.cfg, h.operators), ledger: newObservingLedger(ledger, nil)})
	response := doConsoleRequest(t, consoleRequest{method: http.MethodGet, path: "/api/console/ops-events?limit=1", token: consoleAuditorToken, handler: api})
	if response.Code != http.StatusOK {
		t.Fatalf("history status=%d body=%s", response.Code, response.Body.String())
	}
	var body struct {
		Events []OpsEventWire `json:"events"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Events) != 1 || body.Events[0].TraceID != "trace-demo" {
		t.Fatalf("events=%+v", body.Events)
	}
	if strings.Contains(response.Body.String(), "private") || strings.Contains(response.Body.String(), "inputText") {
		t.Fatal("history leaked conversation content")
	}
	denied := doConsoleRequest(t, consoleRequest{method: http.MethodGet, path: "/api/console/ops-events", handler: api})
	if denied.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated history status=%d", denied.Code)
	}
}

func TestOpsSocketWriterRenewsAnExpiredDeadline(t *testing.T) {
	upgrader := websocket.Upgrader{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.SetWriteDeadline(time.Now().Add(-time.Second))
		writer := &opsSocketWriter{conn: conn}
		if err := writer.WriteJSON(map[string]string{"type": "ops_event"}); err != nil {
			t.Errorf("write after idle: %v", err)
		}
	}))
	defer server.Close()
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(time.Second))
	var value map[string]string
	if err := conn.ReadJSON(&value); err != nil {
		t.Fatal(err)
	}
	if value["type"] != "ops_event" {
		t.Fatalf("message=%v", value)
	}
}
