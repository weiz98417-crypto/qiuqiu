package matchstate

import (
	"context"
	"errors"
	"testing"
)

func goalCommand(id string) CompositionCommand {
	return CompositionCommand{CommandID: id, Mode: "publish", OperatorID: "director", Composition: Composition{ID: id, Period: "second_half", Clock: "62:00", Description: "进球", Response: CompositionResponse{Mode: "auto", Intensity: 3}, Outcomes: []FormalOutcome{{ID: "result", Kind: "goal", TeamID: "home", Ruling: "valid", Review: "checking", Verification: "partial", Goal: &GoalOutcome{Attribution: "normal", Scorer: Actor{Kind: "unknown", State: "unknown", TeamID: "home"}, Assist: Assist{State: "unknown"}}}}}}
}
func TestCompositionCalibrationAndCorrection(t *testing.T) {
	s := NewStore()
	ctx := context.Background()
	cal := goalCommand("cal")
	cal.Composition.Outcomes = []FormalOutcome{{ID: "cal", Kind: "score_calibration", Ruling: "valid", Review: "none", Verification: "confirmed", Source: "official", Calibration: &Calibration{Before: Score{}, After: Score{Home: 1}, Reason: "接入比赛"}}}
	r, err := s.PublishComposition(ctx, "m", cal)
	if err != nil {
		t.Fatal(err)
	}
	cmd := goalCommand("goal")
	cmd.ExpectedMatchFactVersion = r.MatchFactVersion
	cmd.Composition.Outcomes[0].Goal.CalibrationFactID = r.Composition.Outcomes[0].FactID
	r, err = s.PublishComposition(ctx, "m", cmd)
	if err != nil || r.Snapshot.Score.Home != 1 {
		t.Fatalf("covered goal: %+v %v", r, err)
	}
	if got := s.PublicSnapshot("m").Score.Home; got != 1 {
		t.Fatalf("public score %d", got)
	}
	cmd = CompositionCommand{CommandID: "assist", OperatorID: "director", Mode: "publish", ExpectedRevision: r.Composition.Revision, ExpectedMatchFactVersion: r.MatchFactVersion, Reason: "补充助攻", Composition: r.Composition}
	cmd.Composition.Outcomes[0].Goal.Assist = Assist{State: "none"}
	r, err = s.PublishComposition(ctx, "m", cmd)
	if err != nil || r.Snapshot.Score.Home != 1 || r.Publication.ResponseMode != "facts_only" {
		t.Fatalf("supplement %+v %v", r, err)
	}
	if _, err = s.PreviewComposition(ctx, "m", cmd); err != nil {
		t.Fatalf("lost receipt retry preview: %v", err)
	}
	cmd = CompositionCommand{CommandID: "cancel", OperatorID: "director", Mode: "publish", ExpectedRevision: r.Composition.Revision, ExpectedMatchFactVersion: r.MatchFactVersion, Reason: "VAR推翻", Composition: r.Composition}
	cmd.Composition.Outcomes[0].Ruling = "invalid"
	cmd.Composition.Outcomes[0].Review = "complete"
	r, err = s.PublishComposition(ctx, "m", cmd)
	if err != nil || r.Snapshot.Score.Home != 0 {
		t.Fatalf("cancel %+v %v", r, err)
	}
	if got := s.PublicSnapshot("m").Score.Home; got != 0 {
		t.Fatalf("public cancelled score %d", got)
	}
}
func TestCompositionRejectsCyclesAndInvalidClock(t *testing.T) {
	s := NewStore()
	ctx := context.Background()
	cmd := goalCommand("cycle")
	for _, v := range []struct{ id, target, relation string }{{"a", "b", "follows"}, {"b", "c", "follows"}, {"c", "a", "follows"}, {"d", "a", "precedes"}} {
		cmd.Composition.Actions = append(cmd.Composition.Actions, FootballAction{ID: v.id, Kind: "pass", TeamID: "home", Actors: []Actor{{Kind: "unknown", State: "unknown"}}, TargetActionID: v.target, Relation: v.relation})
	}
	if _, err := s.PublishComposition(ctx, "m", cmd); !errors.Is(err, ErrInvalid) {
		t.Fatalf("cycle accepted: %v", err)
	}
	cmd.Composition.Actions = nil
	cmd.Composition.Clock = "62:00garbage"
	if _, err := s.PublishComposition(ctx, "m", cmd); !errors.Is(err, ErrInvalid) {
		t.Fatalf("clock accepted: %v", err)
	}
}
func TestCompositionCandidateAndShootoutRetake(t *testing.T) {
	s := NewStore()
	ctx := context.Background()
	cmd := goalCommand("candidate")
	cmd.Mode = "candidate"
	r, err := s.PublishComposition(ctx, "m", cmd)
	if err != nil || r.Snapshot.Score.Home != 0 {
		t.Fatalf("candidate %+v %v", r, err)
	}
	cmd.CommandID = "confirm"
	cmd.Composition = r.Composition
	cmd.ExpectedRevision = r.Composition.Revision
	cmd.ExpectedMatchFactVersion = r.MatchFactVersion
	cmd.Reason = "确认"
	cmd.Mode = "publish"
	r, err = s.PublishComposition(ctx, "m", cmd)
	if err != nil || r.Snapshot.Score.Home != 1 {
		t.Fatalf("confirm %+v %v", r, err)
	}
	kick := goalCommand("kick")
	kick.Composition.Period = "shootout"
	kick.ExpectedMatchFactVersion = r.MatchFactVersion
	kick.Composition.Outcomes = nil
	kick.Composition.ShootoutKicks = []ShootoutKick{{ID: "attempt1", OpportunityID: "chance1", TeamID: "home", KickNumber: 1, AttemptNumber: 1, Kicker: Actor{Kind: "unknown", State: "unknown", TeamID: "home"}, Goalkeeper: Actor{Kind: "unknown", State: "unknown", TeamID: "away"}, Result: "scored", Ruling: "valid"}}
	r, err = s.PublishComposition(ctx, "m", kick)
	if err != nil || r.Snapshot.ShootoutScore.Home != 1 || r.Snapshot.Score.Home != 1 {
		t.Fatalf("shootout %+v %v", r, err)
	}
	kick.CommandID = "retake"
	kick.Composition = r.Composition
	kick.ExpectedRevision = r.Composition.Revision
	kick.ExpectedMatchFactVersion = r.MatchFactVersion
	kick.Reason = "重罚"
	kick.Composition.ShootoutKicks[0].Ruling = "invalid"
	k := kick.Composition.ShootoutKicks[0]
	k.ID = "attempt2"
	k.FactID = ""
	k.FactRevision = 0
	k.AttemptNumber = 2
	k.PreviousAttemptID = "attempt1"
	k.Ruling = "valid"
	kick.Composition.ShootoutKicks = append(kick.Composition.ShootoutKicks, k)
	r, err = s.PublishComposition(ctx, "m", kick)
	if err != nil || r.Snapshot.ShootoutScore.Home != 1 {
		t.Fatalf("retake %+v %v", r, err)
	}
}

func TestCompositionWholeEventAndReplay(t *testing.T) {
	s := NewStore()
	ctx := context.Background()
	cmd := CompositionCommand{CommandID: "one", Mode: "publish", OperatorID: "director", Composition: Composition{ID: "attack", Period: "second_half", Clock: "62:00", Description: "西班牙补射得分", Response: CompositionResponse{Mode: "auto", Intensity: 3}, Actions: []FootballAction{{ID: "pass", Kind: "pass", TeamID: "home", Actors: []Actor{{Kind: "player", State: "known", Name: "亚马尔", TeamID: "home"}}}, {ID: "save", Kind: "save", TeamID: "away", TargetActionID: "pass", Relation: "targets", Actors: []Actor{{Kind: "player", State: "known", Name: "诺伊尔", TeamID: "away"}}}}, Outcomes: []FormalOutcome{{ID: "goal", Kind: "goal", TeamID: "home", Ruling: "valid", Review: "checking", Verification: "partial", Goal: &GoalOutcome{Attribution: "normal", Scorer: Actor{Kind: "unknown", State: "unknown", TeamID: "home"}, Assist: Assist{State: "unknown"}}}}}}
	ch, stop := s.Subscribe("test")
	defer stop()
	first, err := s.PublishComposition(ctx, "test", cmd)
	if err != nil {
		t.Fatal(err)
	}
	if first.Snapshot.Score.Home != 1 || len(first.Composition.Actions) != 2 {
		t.Fatalf("lost event: %+v", first)
	}
	envelope := <-ch
	if envelope.Publication == nil || len(envelope.Publication.FactIDs) != 1 {
		t.Fatal("not grouped")
	}
	again, err := s.PublishComposition(ctx, "test", cmd)
	if err != nil || !again.Replayed || again.Composition.Revision != 1 || len(s.Events("test")) != 1 {
		t.Fatalf("duplicate: %+v %v", again, err)
	}
	cmd.CommandID = "bad"
	cmd.ExpectedMatchFactVersion = first.MatchFactVersion
	cmd.Composition.ID = "bad"
	cmd.Composition.Actions[1].TargetActionID = "absent"
	if _, err = s.PublishComposition(ctx, "test", cmd); !errors.Is(err, ErrInvalid) {
		t.Fatalf("dangling link: %v", err)
	}
	if len(s.Events("test")) != 1 {
		t.Fatal("partial child persisted")
	}
}
