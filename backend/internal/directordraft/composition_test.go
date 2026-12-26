package directordraft

import (
	"qiuqiu/internal/matchstate"
	"testing"
)

func TestVoiceCompositionPreservesBothSidesButCannotConfirmFacts(t *testing.T) {
	input := &VoiceComposition{Actions: []matchstate.FootballAction{
		{ID: "pass", Kind: "pass", TeamID: "home", Actors: []matchstate.Actor{{Name: "亚马尔"}}},
		{ID: "block", Kind: "block", TeamID: "away", Actors: []matchstate.Actor{{Name: "吕迪格"}}, TargetActionID: "pass", Relation: "targets"},
	}, Outcomes: []matchstate.FormalOutcome{{ID: "goal", Kind: "goal", FactID: "forged", FactRevision: 5, Ruling: "valid", ActionIDs: []string{"pass", "block"}, Goal: &matchstate.GoalOutcome{Attribution: "normal", Scorer: matchstate.Actor{Name: "莫拉塔"}, CalibrationFactID: "forged-cal", Assist: matchstate.Assist{State: "known", Player: &matchstate.Actor{Name: "亚马尔"}}}}}}
	c := voiceComposition(input, matchstate.MatchConfig{HomeTeam: "西班牙", AwayTeam: "德国", HomePlayers: []matchstate.Player{{Name: "亚马尔"}, {Name: "莫拉塔"}}, AwayPlayers: []matchstate.Player{{Name: "吕迪格"}}})
	if len(c.Actions) != 2 || c.Actions[0].Actors[0].TeamID != "home" || c.Actions[1].Actors[0].TeamID != "away" || c.Actions[1].TargetActionID != c.Actions[0].ID {
		t.Fatalf("lost process: %+v", c)
	}
	o := c.Outcomes[0]
	if o.Ruling != "pending" || o.FactID != "" || o.FactRevision != 0 || o.Goal.CalibrationFactID != "" || o.Goal.Assist.State != "unknown" {
		t.Fatalf("voice granted authority: %+v", o)
	}
	if o.ActionIDs[1] != c.Actions[1].ID || o.Goal.Scorer.Name != "莫拉塔" {
		t.Fatalf("lost stable references: %+v", o)
	}
}
