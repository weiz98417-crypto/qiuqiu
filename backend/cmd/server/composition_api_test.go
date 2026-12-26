package main

import (
	"encoding/json"
	"net/http"
	"testing"

	"qiuqiu/internal/matchstate"
)

func apiCompositionCommand() matchstate.CompositionCommand {
	return matchstate.CompositionCommand{CommandID: "full-attack", OperatorID: "spoofed", Mode: "publish", Composition: matchstate.Composition{ID: "attack", Period: "second_half", Clock: "62:00", Description: "西班牙连续进攻", Response: matchstate.CompositionResponse{Mode: "auto", Intensity: 3}, Actions: []matchstate.FootballAction{{ID: "pass", Kind: "pass", TeamID: "home", Actors: []matchstate.Actor{{Kind: "player", State: "known", Name: "亚马尔", TeamID: "home"}}}, {ID: "block", Kind: "block", TeamID: "away", Actors: []matchstate.Actor{{Kind: "player", State: "known", Name: "吕迪格", TeamID: "away"}}, TargetActionID: "pass", Relation: "targets"}}, Outcomes: []matchstate.FormalOutcome{{ID: "goal", Kind: "goal", TeamID: "home", Ruling: "valid", Review: "checking", Verification: "partial", Goal: &matchstate.GoalOutcome{Attribution: "normal", Scorer: matchstate.Actor{Kind: "unknown", State: "unknown", TeamID: "home"}, Assist: matchstate.Assist{State: "unknown"}}}}}}
}

func TestCompositionHTTPAuthAtomicPublishRevisionAndReplay(t *testing.T) {
	h := newConsoleHarness(t)
	h.seedOperators(t)
	h.seedLiveMatch(t)
	cmd := apiCompositionCommand()
	send := func(method, path, token string, body any) *httpResponseForComposition {
		t.Helper()
		var raw []byte
		if body != nil {
			var err error
			raw, err = json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
		}
		r := doConsoleRequest(t, consoleRequest{method: method, path: path, token: token, body: string(raw), handler: h.matchAPI})
		return &httpResponseForComposition{r.Code, r.Body.Bytes(), r.Header().Get("Idempotency-Replayed")}
	}
	path := "/api/matches/m1/compositions"
	if r := send("POST", path, "", cmd); r.status != http.StatusUnauthorized {
		t.Fatalf("unauthenticated: %+v", r)
	}
	if r := send("POST", path, consoleAuditorToken, cmd); r.status != http.StatusForbidden {
		t.Fatalf("read-only write: %+v", r)
	}
	if r := send("GET", path, consoleAuditorToken, nil); r.status != http.StatusOK {
		t.Fatalf("auditor read: %+v", r)
	}
	preview := send("POST", path+"/preview", consoleDirectorToken, cmd)
	if preview.status != http.StatusOK || len(h.store.Events("m1")) != 0 {
		t.Fatalf("preview mutated or failed: %+v", preview)
	}
	r := send("POST", path, consoleDirectorToken, cmd)
	if r.status != http.StatusOK {
		t.Fatalf("publish: %s", r.body)
	}
	var first matchstate.CompositionResult
	if err := json.Unmarshal(r.body, &first); err != nil {
		t.Fatal(err)
	}
	if first.Snapshot.Score.Home != 1 || len(first.Composition.Actions) != 2 {
		t.Fatalf("whole event lost: %+v", first)
	}
	if ev := h.store.Events("m1")[0]; ev.OperatorID != "operator:"+consoleDirectorName {
		t.Fatalf("identity spoof accepted: %+v", ev)
	}
	replay := send("POST", path, consoleDirectorToken, cmd)
	if replay.status != 200 || replay.replayed != "true" || len(h.store.Events("m1")) != 1 {
		t.Fatalf("retry duplicated event: %+v", replay)
	}
	cmd.CommandID = "supplement"
	cmd.ExpectedRevision = 1
	cmd.ExpectedMatchFactVersion = first.MatchFactVersion
	cmd.Composition = first.Composition
	cmd.Reason = "补确认没有助攻"
	cmd.Composition.Outcomes[0].Goal.Assist.State = "none"
	if r := send("POST", path, consoleDirectorToken, cmd); r.status != 400 {
		t.Fatalf("revision bypassed creation route: %+v", r)
	}
	revised := send("POST", path+"/attack/revisions", consoleDirectorToken, cmd)
	if revised.status != 200 {
		t.Fatalf("revise: %s", revised.body)
	}
	var next matchstate.CompositionResult
	if err := json.Unmarshal(revised.body, &next); err != nil {
		t.Fatal(err)
	}
	if next.Snapshot.Score.Home != 1 || next.Publication.ResponseMode != "facts_only" {
		t.Fatalf("supplement re-scored/spoke: %+v", next)
	}
	cmd.CommandID = "stale"
	cmd.Reason = "另一个操作者的旧版本"
	if r := send("POST", path+"/attack/revisions", consoleDirectorToken, cmd); r.status != 409 {
		t.Fatalf("stale revision: %+v", r)
	}
	if r := send("GET", path+"/attack/revisions", consoleAuditorToken, nil); r.status != 200 {
		t.Fatalf("history: %+v", r)
	}
	legacy := send("POST", "/api/matches/m1/facts/"+next.Composition.Outcomes[0].FactID+"/revoke", consoleDirectorToken, map[string]string{"reason": "单事实绕过"})
	if legacy.status != 400 {
		t.Fatalf("typed child bypassed parent: %+v", legacy)
	}
}

type httpResponseForComposition struct {
	status   int
	body     []byte
	replayed string
}

func TestClockHTTPPublishesStageWithAttributedHistory(t *testing.T) {
	h := newConsoleHarness(t)
	h.seedOperators(t)
	h.seedLiveMatch(t)
	r := doConsoleRequest(t, consoleRequest{method: "PATCH", path: "/api/matches/m1/clock", token: consoleDirectorToken, idempotencyKey: "start-half", body: `{"action":"apply_stage","period":"first_half","expectedVersion":0,"commandId":"first-half","operatorId":"spoofed","reason":"裁判鸣哨","reference":"比赛画面"}`, handler: h.matchAPI})
	if r.Code != 200 {
		t.Fatalf("clock: %s", r.Body)
	}
	var result struct {
		Clock    matchstate.MatchClock `json:"clock"`
		Snapshot matchstate.Snapshot   `json:"snapshot"`
	}
	decodeConsoleJSON(t, r, &result)
	if result.Clock.Period != "first_half" || !result.Clock.Running || result.Snapshot.MatchClock.Period != "first_half" {
		t.Fatalf("clock and snapshot diverged: %+v", result)
	}
	history := doConsoleRequest(t, consoleRequest{method: "GET", path: "/api/matches/m1/clock/history", token: consoleAuditorToken, handler: h.matchAPI})
	var rows struct {
		Operations []matchstate.ClockOperation `json:"operations"`
	}
	decodeConsoleJSON(t, history, &rows)
	if history.Code != 200 || len(rows.Operations) != 1 || rows.Operations[0].OperatorID != "operator:"+consoleDirectorName || rows.Operations[0].FactID == "" {
		t.Fatalf("history: %s", history.Body)
	}
}
