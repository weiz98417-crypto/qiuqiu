package matchstate

import "sort"

// Start and end facts remain separately versioned. The effective view resolves
// the explicit FactID link, so undoing an end restores the original open state.
func validateTimeRange(start, end string) error {
	a, err := parseCompositionClock(start)
	if err != nil {
		return err
	}
	if end == "" {
		return nil
	}
	b, err := parseCompositionClock(end)
	if err != nil {
		return err
	}
	if b < a {
		return compositionError("结束时间不能早于开始时间")
	}
	return nil
}

func tacticalFacts(events []MatchEvent) map[string]TacticalState {
	states := map[string]TacticalState{}
	for _, e := range events {
		if !IsPublicFact(e) || e.FormalOutcome == nil || e.FormalOutcome.Kind != "tactical_state" || e.FormalOutcome.Ruling != "valid" || e.FormalOutcome.TacticalState == nil {
			continue
		}
		p := *e.FormalOutcome.TacticalState
		p.FactID = e.FactID
		p.FactRevision = e.FactRevision
		states[e.FactID] = p
	}
	return states
}

func validateTacticalReferences(events []MatchEvent) error {
	states := tacticalFacts(events)
	ended := map[string]bool{}
	for _, p := range states {
		if p.EndsStateID == "" {
			continue
		}
		target, ok := states[p.EndsStateID]
		if !ok || target.EndsStateID != "" || target.FactID == p.FactID || target.TeamID != p.TeamID {
			return compositionError("请选择同队已发布的原始战术状态 FactID")
		}
		if target.EndClock != "" || ended[target.FactID] {
			return compositionError("该战术状态已结束，请更正原结束记录")
		}
		if err := validateTimeRange(target.StartClock, p.EndClock); err != nil {
			return err
		}
		ended[target.FactID] = true
	}
	return nil
}

func projectTacticalStates(events []MatchEvent) []TacticalState {
	states := tacticalFacts(events)
	out := []TacticalState{}
	for _, p := range states {
		if p.EndsStateID != "" {
			continue
		}
		for _, end := range states {
			if end.EndsStateID == p.FactID {
				p.EndClock = end.EndClock
			}
		}
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].FactID < out[j].FactID })
	return out
}
