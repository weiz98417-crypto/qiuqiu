package companion

import (
	"context"
	"qiuqiu/internal/matchstate"
	"strings"
	"testing"
)

func TestCompositionContextPreservesBothSidesAndUnknownAssist(t *testing.T) {
	s := matchstate.NewStore()
	ctx := context.Background()
	s.SetConfig("m", matchstate.MatchConfig{HomeTeam: "西班牙", AwayTeam: "德国"})
	c := matchstate.Composition{ID: "attack", Period: "second_half", Clock: "62:00", Response: matchstate.CompositionResponse{Mode: "auto", Intensity: 3}, Actions: []matchstate.FootballAction{{ID: "pass", Kind: "pass", TeamID: "home", Actors: []matchstate.Actor{{Kind: "player", State: "known", Name: "亚马尔", TeamID: "home"}}}, {ID: "save", Kind: "save", TeamID: "away", Actors: []matchstate.Actor{{Kind: "player", State: "known", Name: "诺伊尔", TeamID: "away"}}, Relation: "targets", TargetActionID: "pass"}}, Outcomes: []matchstate.FormalOutcome{{ID: "goal", Kind: "goal", TeamID: "home", Ruling: "valid", Review: "checking", Verification: "partial", Goal: &matchstate.GoalOutcome{Attribution: "normal", Scorer: matchstate.Actor{Kind: "player", State: "known", Name: "奥尔莫", TeamID: "home"}, Assist: matchstate.Assist{State: "unknown"}}}}}
	first, err := s.PublishComposition(ctx, "m", matchstate.CompositionCommand{CommandID: "publish", Mode: "publish", OperatorID: "d", Composition: c})
	if err != nil {
		t.Fatal(err)
	}
	tools := NewStoreMemoryTools(s)
	events, err := tools.EventsByPlayer(ctx, "m", "诺伊尔", 5)
	if err != nil || len(events) != 1 || !strings.Contains(events[0].Description, "助攻待核实") {
		t.Fatalf("both-side process missing: %+v %v", events, err)
	}
	recent, _ := tools.RecentEvents(ctx, "m", 10)
	if len(recent) != 1 {
		t.Fatalf("child fact repeated: %+v", recent)
	}
	snapshot, _ := tools.Snapshot(ctx, "m")
	claim, _, ok := assessMatchClaim("奥尔莫进球了", snapshot, recent)
	if !ok || claim.Status != ClaimStatusConfirmed || claim.ActualTeam != "西班牙" {
		t.Fatalf("typed claim lost: %+v", claim)
	}
	c.ID = "calibration"
	c.Outcomes = []matchstate.FormalOutcome{{ID: "calibration", Kind: "score_calibration", Ruling: "valid", Review: "none", Verification: "confirmed", Source: "官方", Calibration: &matchstate.Calibration{Before: matchstate.Score{Home: 1}, After: matchstate.Score{Home: 2}, Reason: "补漏比分"}}}
	c.Actions = nil
	if _, err = s.PublishComposition(ctx, "m", matchstate.CompositionCommand{CommandID: "calibration", Mode: "publish", OperatorID: "d", ExpectedMatchFactVersion: first.MatchFactVersion, Composition: c}); err != nil {
		t.Fatal(err)
	}
	snapshot, _ = tools.Snapshot(ctx, "m")
	recent, _ = tools.RecentEvents(ctx, "m", 10)
	claim, _, ok = assessMatchClaim("西班牙2比0德国", snapshot, recent)
	if !ok || claim.Status != ClaimStatusConfirmed {
		t.Fatalf("authoritative calibration was rejected by legacy score heuristics: %+v", claim)
	}
}
