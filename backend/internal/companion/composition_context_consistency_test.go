package companion

import (
	"context"
	"testing"

	"qiuqiu/internal/matchstate"
)

func TestCompositionContextReadsOnePublishedRevision(t *testing.T) {
	for _, byPlayer := range []bool{false, true} {
		name := "recent"
		if byPlayer {
			name = "player"
		}
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			s := matchstate.NewStore()
			first, err := s.PublishComposition(ctx, "m", matchstate.CompositionCommand{
				CommandID: "goal", Mode: "publish", OperatorID: "director",
				Composition: matchstate.Composition{
					ID: "goal", Period: "second_half", Clock: "62:00",
					Response: matchstate.CompositionResponse{Mode: "auto", Intensity: 3},
					Outcomes: []matchstate.FormalOutcome{{
						ID: "goal", Kind: "goal", TeamID: "home", Ruling: "valid", Review: "checking", Verification: "partial",
						Goal: &matchstate.GoalOutcome{Attribution: "normal", Scorer: matchstate.Actor{Kind: "player", State: "known", Name: "奥尔莫", TeamID: "home"}, Assist: matchstate.Assist{State: "unknown"}},
					}},
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			factID := first.Composition.Outcomes[0].FactID
			cancelled := false
			s.SetFactProjectionAuditObserver(func(matchstate.FactProjectionAudit) {
				// The audit runs after the first read captures the valid goal. A VAR
				// correction at this boundary must not mix its score into that read.
				s.SetFactProjectionAuditObserver(nil)
				cmd := matchstate.CompositionCommand{CommandID: "cancel", Mode: "publish", OperatorID: "director", ExpectedRevision: first.Composition.Revision, ExpectedMatchFactVersion: first.MatchFactVersion, Reason: "VAR取消", Composition: first.Composition}
				cmd.Composition.Outcomes[0].Ruling = "invalid"
				cmd.Composition.Outcomes[0].Review = "complete"
				if _, err := s.PublishComposition(ctx, "m", cmd); err != nil {
					t.Fatal(err)
				}
				cancelled = true
			})
			tools := NewStoreMemoryTools(s)
			read := func() ([]matchstate.MatchEvent, error) {
				if byPlayer {
					return tools.EventsByPlayer(ctx, "m", "奥尔莫", 10)
				}
				return tools.RecentEvents(ctx, "m", 10)
			}
			check := func(events []matchstate.MatchEvent, err error, revision int, ruling string, score int) {
				t.Helper()
				if err != nil || len(events) != 1 || events[0].Publication == nil {
					t.Fatalf("want one parent without duplicate child facts: %+v %v", events, err)
				}
				c := events[0].Publication.Composition
				if c.Revision != revision || len(c.Outcomes) != 1 || c.Outcomes[0].FactID != factID || c.Outcomes[0].Ruling != ruling || events[0].Score.Home != score {
					t.Fatalf("mixed publication and fact revisions: %+v", events[0])
				}
			}
			events, err := read()
			if !cancelled {
				t.Fatal("test did not exercise a correction during projection")
			}
			check(events, err, 1, "valid", 1)
			events, err = read()
			check(events, err, 2, "invalid", 0)
		})
	}
}
