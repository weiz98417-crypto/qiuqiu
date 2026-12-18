package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"qiuqiu/internal/auth"
	"qiuqiu/internal/config"
	"qiuqiu/internal/interaction"
	"qiuqiu/internal/memorycontrol"
	"qiuqiu/internal/memoryindex"
	"qiuqiu/internal/privacy"
	"qiuqiu/internal/relationship"

	"github.com/gorilla/websocket"
)

type memoryAPIFixture struct {
	manager       *auth.Manager
	repository    *relationship.MemoryRepository
	director      *relationship.Director
	ledger        *interaction.MemoryLedger
	privacyStore  *privacy.MemoryStore
	privacy       *privacy.Service
	control       *memorycontrol.Service
	handler       http.Handler
	sessionA      auth.Session
	sessionB      auth.Session
	authorization string
	authorizationB string
	now           time.Time
}

func newMemoryAPIFixture(t *testing.T) *memoryAPIFixture {
	t.Helper()
	manager, err := auth.NewManager(auth.NewMemoryStore(), "test-session-signing-key-0123456789")
	if err != nil {
		t.Fatal(err)
	}
	sessionA, err := manager.IssueAnonymous(context.Background(), "device-memory-a")
	if err != nil {
		t.Fatal(err)
	}
	sessionB, err := manager.IssueAnonymous(context.Background(), "device-memory-b")
	if err != nil {
		t.Fatal(err)
	}
	repository := relationship.NewMemoryRepository()
	index := memoryindex.NewService(memoryindex.NewMemoryStore(), nil)
	director := relationship.NewDirector(repository).WithMemoryRecallIndex(index).WithMemoryIndexSync(index)
	ledger := interaction.NewMemoryLedger()
	privacyStore := privacy.NewMemoryStore()
	privacyService := privacy.NewService(privacyStore)
	control := memorycontrol.NewService(director, ledger, privacyService)
	now := time.Now().UTC()
	control.WithNow(func() time.Time { return now })
	handler := handlePrivacyAPI(manager, &config.Config{Environment: "development"}, privacyService, control)
	return &memoryAPIFixture{
		manager: manager, repository: repository, director: director, ledger: ledger,
		privacyStore: privacyStore, privacy: privacyService, control: control, handler: handler,
		sessionA: sessionA, sessionB: sessionB,
		authorization: "Bearer " + sessionA.AccessToken, authorizationB: "Bearer " + sessionB.AccessToken,
		now: now,
	}
}

func (f *memoryAPIFixture) seed(t *testing.T, userID string) {
	t.Helper()
	ctx := context.Background()
	for _, signal := range []relationship.Signal{
		{ID: userID + "-taste", Kind: relationship.SignalUserTurn, UserID: userID, MatchID: "match-1", OccurredAt: f.now,
			User: &relationship.UserSignal{Text: "我更吃高位压迫这一套"}, Grounding: relationship.GroundedContent{Intent: "personal_share", FactMode: relationship.FactModeNone}},
		{ID: userID + "-thread", Kind: relationship.SignalUserTurn, UserID: userID, MatchID: "match-1", OccurredAt: f.now.Add(time.Second),
			User: &relationship.UserSignal{Text: "高位压迫轮转，下场接着聊"}, Grounding: relationship.GroundedContent{Intent: "smalltalk", FactMode: relationship.FactModeNone}},
	} {
		if _, err := f.director.Apply(ctx, signal); err != nil {
			t.Fatalf("seed %s: %v", signal.ID, err)
		}
	}
}

func TestMemoryAPIListsDeletesClearsWithIsolationAndConfirmation(t *testing.T) {
	f := newMemoryAPIFixture(t)
	ctx := context.Background()
	userA := f.sessionA.Claims.Subject
	userB := f.sessionB.Claims.Subject
	if _, err := f.director.SetTalkativeness(ctx, "pref-a", userA, "match-1", "set", relationship.TalkativenessQuiet, f.now); err != nil {
		t.Fatalf("set talkativeness: %v", err)
	}
	f.seed(t, userA)
	f.seed(t, userB)

	unauthorized := doPrivacyRequest(t, f.handler, http.MethodGet, "/api/me/memories", "", "")
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized status = %d body=%s", unauthorized.Code, unauthorized.Body.String())
	}

	listResponse := doPrivacyRequest(t, f.handler, http.MethodGet, "/api/me/memories", "", f.authorization)
	if listResponse.Code != http.StatusOK {
		t.Fatalf("list status=%d body=%s", listResponse.Code, listResponse.Body.String())
	}
	var list struct {
		Memories []struct {
			ID        string `json:"id"`
			Kind      string `json:"kind"`
			KindLabel string `json:"kindLabel"`
			Summary   string `json:"summary"`
			Source    string `json:"source"`
		} `json:"memories"`
		Total     int       `json:"total"`
		UpdatedAt time.Time `json:"updatedAt"`
	}
	if err := json.Unmarshal(listResponse.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if list.Total != 2 || len(list.Memories) != 2 || list.UpdatedAt.IsZero() {
		t.Fatalf("list = %+v", list)
	}
	if list.Memories[0].KindLabel != "偏好" || list.Memories[1].KindLabel != "未完话题" {
		t.Fatalf("kind labels = %+v", list.Memories)
	}
	var tasteID, threadID string
	for _, memory := range list.Memories {
		if memory.Kind == relationship.MemoryKindTasteEvidence {
			tasteID = memory.ID
		} else if memory.Kind == relationship.MemoryKindOpenThread {
			threadID = memory.ID
		}
	}
	for _, forbidden := range []string{`"payload"`, "embedding", userB} {
		if strings.Contains(listResponse.Body.String(), forbidden) {
			t.Fatalf("list response leaked %q: %s", forbidden, listResponse.Body.String())
		}
	}

	// Delete own memory.
	deleted := doPrivacyRequest(t, f.handler, http.MethodDelete, "/api/me/memories/"+tasteID, "", f.authorization)
	if deleted.Code != http.StatusOK {
		t.Fatalf("delete status=%d body=%s", deleted.Code, deleted.Body.String())
	}
	var deleteBody struct {
		Deleted bool   `json:"deleted"`
		ID      string `json:"id"`
	}
	_ = json.Unmarshal(deleted.Body.Bytes(), &deleteBody)
	if !deleteBody.Deleted || deleteBody.ID != tasteID {
		t.Fatalf("delete body = %s", deleted.Body.String())
	}
	repeat := doPrivacyRequest(t, f.handler, http.MethodDelete, "/api/me/memories/"+tasteID, "", f.authorization)
	if repeat.Code != http.StatusNotFound {
		t.Fatalf("repeat delete status=%d body=%s", repeat.Code, repeat.Body.String())
	}
	crossUser := doPrivacyRequest(t, f.handler, http.MethodDelete, "/api/me/memories/"+threadID, "", f.authorizationB)
	if crossUser.Code != http.StatusNotFound {
		t.Fatalf("cross-user delete status=%d body=%s", crossUser.Code, crossUser.Body.String())
	}
	listB := doPrivacyRequest(t, f.handler, http.MethodGet, "/api/me/memories", "", f.authorizationB)
	var listBResult struct {
		Total int `json:"total"`
	}
	_ = json.Unmarshal(listB.Body.Bytes(), &listBResult)
	if listBResult.Total != 2 {
		t.Fatalf("cross-user delete affected user B: %s", listB.Body.String())
	}

	// Clear requires explicit confirmation.
	missingConfirm := doPrivacyRequest(t, f.handler, http.MethodDelete, "/api/me/memories", "", f.authorization)
	if missingConfirm.Code != http.StatusBadRequest {
		t.Fatalf("missing confirm status=%d body=%s", missingConfirm.Code, missingConfirm.Body.String())
	}
	cleared := doPrivacyRequest(t, f.handler, http.MethodDelete, "/api/me/memories", `{"confirm":true}`, f.authorization)
	if cleared.Code != http.StatusOK {
		t.Fatalf("clear status=%d body=%s", cleared.Code, cleared.Body.String())
	}
	var clearBody struct {
		DeletedCount int `json:"deletedCount"`
	}
	_ = json.Unmarshal(cleared.Body.Bytes(), &clearBody)
	if clearBody.DeletedCount != 1 {
		t.Fatalf("clear body = %s", cleared.Body.String())
	}
	afterClear := doPrivacyRequest(t, f.handler, http.MethodGet, "/api/me/memories", "", f.authorization)
	var afterClearList struct {
		Total int `json:"total"`
	}
	_ = json.Unmarshal(afterClear.Body.Bytes(), &afterClearList)
	if afterClearList.Total != 0 {
		t.Fatalf("list after clear = %s", afterClear.Body.String())
	}
	state, _ := f.repository.Load(ctx, userA, "match-1")
	if state.Relationship.Preferences.Talkativeness != relationship.TalkativenessQuiet {
		t.Fatalf("clear lost talkativeness: %+v", state.Relationship.Preferences)
	}
	events, _ := f.ledger.ListUser(ctx, userA, 20)
	auditCount := 0
	for _, event := range events {
		if event.Kind != interaction.KindMemoryControl {
			continue
		}
		auditCount++
		if event.InputText != "" || event.OutputText != "" || event.MemoryAction == "" {
			t.Fatalf("audit not redacted: %+v", event)
		}
	}
	if auditCount != 2 {
		t.Fatalf("audit count = %d, want 2 (delete+clear)", auditCount)
	}
}

func TestMemoryAPIRespectsPrivacyDeletionLock(t *testing.T) {
	f := newMemoryAPIFixture(t)
	ctx := context.Background()
	userID := f.sessionA.Claims.Subject
	f.seed(t, userID)
	if _, err := f.privacy.RequestDeletion(ctx, userID, "test"); err != nil {
		t.Fatalf("request deletion: %v", err)
	}
	list := doPrivacyRequest(t, f.handler, http.MethodGet, "/api/me/memories", "", f.authorization)
	if list.Code != http.StatusConflict {
		t.Fatalf("pending deletion status=%d body=%s", list.Code, list.Body.String())
	}
	if err := f.privacy.ProcessDeletion(ctx, userID); err != nil {
		t.Fatalf("process deletion: %v", err)
	}
	list = doPrivacyRequest(t, f.handler, http.MethodGet, "/api/me/memories", "", f.authorization)
	if list.Code != http.StatusGone {
		t.Fatalf("completed deletion status=%d body=%s", list.Code, list.Body.String())
	}
}

func TestWebSocketMemoryControlMatchesRESTSemanticsAndStopsRecall(t *testing.T) {
	f := newMemoryAPIFixture(t)
	ctx := context.Background()
	userID := f.sessionA.Claims.Subject
	f.seed(t, userID)
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	serverDone := make(chan error, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			serverDone <- err
			return
		}
		defer conn.Close()
		writer := &wsWriter{conn: conn}
		identity := newConnectionIdentity(userID)
		cfg := &config.Config{Environment: "development"}
		for {
			_, payload, err := conn.ReadMessage()
			if err != nil {
				serverDone <- nil
				return
			}
			var request map[string]interface{}
			if json.Unmarshal(payload, &request) != nil {
				continue
			}
			if request["type"] == "memory_control" {
				if handleMemoryControlMessage(context.Background(), writer, identity, cfg, f.control, request) {
					serverDone <- nil
					return
				}
			}
		}
	}))
	defer server.Close()

	connection, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer connection.Close()
	readResult := func() map[string]interface{} {
		t.Helper()
		_ = connection.SetReadDeadline(time.Now().Add(2 * time.Second))
		_, payload, err := connection.ReadMessage()
		if err != nil {
			t.Fatalf("read: %v", err)
		}
		var message map[string]interface{}
		if err := json.Unmarshal(payload, &message); err != nil {
			t.Fatalf("decode: %v", err)
		}
		return message
	}
	send := func(request map[string]interface{}) map[string]interface{} {
		t.Helper()
		if err := connection.WriteJSON(request); err != nil {
			t.Fatalf("write: %v", err)
		}
		return readResult()
	}

	listed := send(map[string]interface{}{"type": "memory_control", "action": "list"})
	if listed["type"] != "memory_control_result" || listed["ok"] != true || listed["action"] != "list" {
		t.Fatalf("list response = %+v", listed)
	}
	memories, _ := listed["memories"].([]interface{})
	if len(memories) != 2 || int(listed["total"].(float64)) != 2 {
		t.Fatalf("ws list = %+v", listed)
	}
	var tasteID string
	for _, item := range memories {
		memory := item.(map[string]interface{})
		if memory["kind"] == relationship.MemoryKindTasteEvidence {
			tasteID, _ = memory["id"].(string)
		}
	}
	if tasteID == "" {
		t.Fatalf("missing taste id in %+v", memories)
	}
	deleted := send(map[string]interface{}{"type": "memory_control", "action": "delete", "memoryId": tasteID})
	if deleted["ok"] != true || deleted["action"] != "delete" || deleted["id"] != tasteID || deleted["deleted"] != true {
		t.Fatalf("ws delete = %+v", deleted)
	}
	repeat := send(map[string]interface{}{"type": "memory_control", "action": "delete", "memoryId": tasteID})
	if repeat["ok"] != false || repeat["error"] != "not_found" {
		t.Fatalf("ws repeat delete = %+v", repeat)
	}
	invalid := send(map[string]interface{}{"type": "memory_control", "action": "explode"})
	if invalid["ok"] != false || invalid["error"] != "invalid_action" {
		t.Fatalf("ws invalid action = %+v", invalid)
	}
	unconfirmed := send(map[string]interface{}{"type": "memory_control", "action": "clear"})
	if unconfirmed["ok"] != false || unconfirmed["error"] != "confirmation_required" {
		t.Fatalf("ws unconfirmed clear = %+v", unconfirmed)
	}
	cleared := send(map[string]interface{}{"type": "memory_control", "action": "clear", "confirm": true})
	if cleared["ok"] != true || cleared["action"] != "clear" || int(cleared["deletedCount"].(float64)) != 1 {
		t.Fatalf("ws clear = %+v", cleared)
	}
	after := send(map[string]interface{}{"type": "memory_control", "action": "list"})
	if int(after["total"].(float64)) != 0 {
		t.Fatalf("ws list after clear = %+v", after)
	}
	_ = connection.Close()
	if err := <-serverDone; err != nil {
		t.Fatalf("server: %v", err)
	}

	// Next user turn must not recall any deleted memory.
	decision, err := f.director.Apply(ctx, relationship.Signal{
		ID: "ws-after-clear", Kind: relationship.SignalUserTurn, UserID: userID, MatchID: "match-2", OccurredAt: f.now.Add(time.Minute),
		User: &relationship.UserSignal{Text: "还记得上次高位压迫吗"}, Grounding: relationship.GroundedContent{Intent: "smalltalk", FactMode: relationship.FactModeNone},
	})
	if err != nil {
		t.Fatalf("next turn: %v", err)
	}
	if len(decision.Memories) != 0 {
		t.Fatalf("deleted memories recalled after WS clear: %+v", decision.Memories)
	}
}
