package directordraft

import (
	"fmt"
	"qiuqiu/internal/matchstate"
	"time"
)

// Suggestions never acquire fact IDs or a confirmed ruling. Resolving a name
// against the roster confirms identity only, not the observed outcome.
func voiceComposition(input *VoiceComposition, config matchstate.MatchConfig) *VoiceComposition {
	if input == nil {
		return nil
	}
	out := &VoiceComposition{Actions: []matchstate.FootballAction{}, Outcomes: []matchstate.FormalOutcome{}}
	ids := map[string]string{}
	prefix := fmt.Sprintf("voice-%d-", time.Now().UnixNano())
	actor := func(a matchstate.Actor) matchstate.Actor {
		team, _, name, known := resolvePlayer(a.Name, config)
		if known {
			return matchstate.Actor{Kind: "player", State: "known", Name: name, TeamID: team}
		}
		if a.Kind == "team" && a.State == "known" && (a.TeamID == "home" || a.TeamID == "away") {
			return a
		}
		return matchstate.Actor{Kind: "unknown", State: "unknown", Name: a.Name, TeamID: a.TeamID}
	}
	for i, a := range input.Actions {
		ids[a.ID] = fmt.Sprintf("%sa%d", prefix, i)
	}
	for i, a := range input.Actions {
		a.ID = fmt.Sprintf("%sa%d", prefix, i)
		if a.TargetActionID != "" {
			a.TargetActionID = ids[a.TargetActionID]
		}
		for j, p := range a.Actors {
			a.Actors[j] = actor(p)
		}
		if len(a.Actors) == 0 {
			a.Actors = []matchstate.Actor{{Kind: "unknown", State: "unknown", TeamID: a.TeamID}}
		}
		if a.Target != nil {
			p := actor(*a.Target)
			a.Target = &p
		}
		out.Actions = append(out.Actions, a)
	}
	for i, o := range input.Outcomes {
		o.ID = fmt.Sprintf("%sr%d", prefix, i)
		o.FactID = ""
		o.FactRevision = 0
		o.Ruling = "pending"
		o.Review = "none"
		o.Verification = "partial"
		o.Source = "语音口述待核对"
		o.Calibration = nil
		for j, id := range o.ActionIDs {
			o.ActionIDs[j] = ids[id]
		}
		for j, p := range o.Participants {
			o.Participants[j].Actor = actor(p.Actor)
		}
		if o.Goal != nil {
			o.Goal.Scorer = actor(o.Goal.Scorer)
			o.Goal.CalibrationFactID = ""
			o.Goal.Assist = matchstate.Assist{State: "unknown"}
		}
		out.Outcomes = append(out.Outcomes, o)
	}
	return out
}
