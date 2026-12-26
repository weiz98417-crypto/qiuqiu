package matchstate

import (
	"context"
	"strings"
	"testing"
)

func TestCompositionProcessSurvivesSnapshotAndRetainsHistory(t *testing.T) {
	s := NewStore()
	ctx := context.Background()
	cmd := goalCommand("process")
	cmd.Composition.Outcomes = nil
	cmd.Composition.Actions = []FootballAction{{ID: "pass", Kind: "pass", TeamID: "home", Actors: []Actor{{Kind: "player", State: "known", Name: "亚马尔", TeamID: "home"}}, Result: ActionResult{Main: "completed"}}}
	r, err := s.PublishComposition(ctx, "m", cmd)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := s.PublicSnapshot("m")
	if len(snapshot.Compositions) != 1 || snapshot.Score != (Score{}) || len(s.PublicEvents("m")) != 0 {
		t.Fatalf("process became a formal fact or disappeared: %+v", snapshot)
	}
	contextEvents := ContextEvents(snapshot, s.PublicEvents("m"))
	if len(contextEvents) != 1 || !EventHasPlayer(contextEvents[0], "亚马尔") || !strings.Contains(contextEvents[0].Description, "传球") {
		t.Fatalf("missing player process context: %+v", contextEvents)
	}
	cmd = CompositionCommand{CommandID: "process-2", OperatorID: "director", ExpectedRevision: 1, ExpectedMatchFactVersion: r.MatchFactVersion, Reason: "补充动作", Mode: "publish", Composition: r.Composition}
	cmd.Composition.Actions[0].Note = "右路"
	r, err = s.PublishComposition(ctx, "m", cmd)
	if err != nil {
		t.Fatal(err)
	}
	if r.Publication.ResponseMode != "facts_only" {
		t.Fatal("ordinary supplement caused a response")
	}
	history, err := s.CompositionHistory(ctx, "m", r.Composition.ID)
	if err != nil || len(history) != 2 || history[0].Actions[0].Note != "" || history[1].Actions[0].Note != "右路" {
		t.Fatalf("history changed: %+v %v", history, err)
	}
}

func TestCandidateConfirmationAndMajorSupplementAreResponseEligible(t *testing.T) {
	s := NewStore()
	ctx := context.Background()
	cmd := goalCommand("candidate-response")
	cmd.Mode = "candidate"
	r, err := s.PublishComposition(ctx, "m", cmd)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.PublicSnapshot("m").Compositions) != 0 {
		t.Fatal("candidate process leaked")
	}
	cmd = CompositionCommand{CommandID: "confirm", OperatorID: "director", ExpectedRevision: 1, ExpectedMatchFactVersion: r.MatchFactVersion, Mode: "publish", Reason: "现场确认", Composition: r.Composition}
	r, err = s.PublishComposition(ctx, "m", cmd)
	if err != nil || r.Publication.ResponseMode != "auto" {
		t.Fatalf("initial confirmation suppressed: %+v %v", r, err)
	}
	cmd = CompositionCommand{CommandID: "red", OperatorID: "director", ExpectedRevision: 2, ExpectedMatchFactVersion: r.MatchFactVersion, Mode: "publish", Reason: "补红牌", Composition: r.Composition}
	cmd.Composition.Outcomes = append(cmd.Composition.Outcomes, FormalOutcome{ID: "red", Kind: "discipline", Detail: "red_card", TeamID: "away", Ruling: "valid", Review: "none", Verification: "confirmed"})
	r, err = s.PublishComposition(ctx, "m", cmd)
	if err != nil || r.Publication.ResponseMode != "auto" {
		t.Fatalf("major supplement suppressed: %+v %v", r, err)
	}
	found := false
	for _, e := range s.PublicEvents("m") {
		if e.EventType == "red_card" {
			found = true
		}
	}
	if !found {
		t.Fatal("red card missing from compatible fact reads")
	}
}
