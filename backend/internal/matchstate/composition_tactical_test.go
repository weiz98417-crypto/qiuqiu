package matchstate

import (
	"context"
	"errors"
	"testing"
)

func TestTacticalStateStartsEndsAndUndoRestoresState(t *testing.T) {
	s := NewStore()
	ctx := context.Background()
	cmd := goalCommand("state")
	cmd.Composition.Outcomes = nil
	cmd.Composition.TacticalStates = []TacticalState{{ID: "press", TeamID: "home", Kind: "press", Content: "高位压迫", StartClock: "60:00"}}
	r, err := s.PublishComposition(ctx, "m", cmd)
	if err != nil {
		t.Fatal(err)
	}
	factID := r.Composition.TacticalStates[0].FactID
	end := goalCommand("end")
	end.ExpectedMatchFactVersion = r.MatchFactVersion
	end.Composition.Outcomes = nil
	end.Composition.TacticalStates = []TacticalState{{ID: "end-press", TeamID: "home", Kind: "press", Content: "结束高位压迫", StartClock: "60:00", EndClock: "70:00", EndsStateID: factID}}
	r, err = s.PublishComposition(ctx, "m", end)
	if err != nil {
		t.Fatal(err)
	}
	states := s.PublicSnapshot("m").TacticalStates
	if len(states) != 1 || states[0].FactID != factID || states[0].EndClock != "70:00" {
		t.Fatalf("state end not resolved: %+v", states)
	}
	undo := CompositionCommand{CommandID: "undo-end", Mode: "revoke", OperatorID: "director", ExpectedRevision: r.Composition.Revision, ExpectedMatchFactVersion: r.MatchFactVersion, Reason: "核对后继续压迫", Composition: r.Composition}
	if _, err = s.PublishComposition(ctx, "m", undo); err != nil {
		t.Fatal(err)
	}
	states = s.PublicSnapshot("m").TacticalStates
	if len(states) != 1 || states[0].EndClock != "" {
		t.Fatalf("revoked end left stale state: %+v", states)
	}
}

func TestCompositionRejectsImpossibleTimeRangesAndStateReferences(t *testing.T) {
	for _, tc := range []struct{ name, start, end, ref string }{{"bad-start", "bad", "", ""}, {"reversed", "70:00", "60:00", ""}, {"missing-ref", "60:00", "70:00", "missing"}, {"end-needs-time", "60:00", "", "missing"}} {
		t.Run(tc.name, func(t *testing.T) {
			s := NewStore()
			cmd := goalCommand(tc.name)
			cmd.Composition.Outcomes = nil
			cmd.Composition.TacticalStates = []TacticalState{{ID: "s", TeamID: "home", Kind: "press", Content: "压迫", StartClock: tc.start, EndClock: tc.end, EndsStateID: tc.ref}}
			if _, err := s.PublishComposition(context.Background(), "m", cmd); !errors.Is(err, ErrInvalid) {
				t.Fatalf("invalid state accepted: %v", err)
			}
		})
	}
	s := NewStore()
	cmd := goalCommand("bad-range")
	cmd.Composition.EndClock = "61:00"
	if _, err := s.PublishComposition(context.Background(), "m", cmd); !errors.Is(err, ErrInvalid) {
		t.Fatalf("reversed event range accepted: %v", err)
	}
}
