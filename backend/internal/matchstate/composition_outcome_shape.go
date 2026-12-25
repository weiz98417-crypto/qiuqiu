package matchstate

// Editing a result's type may leave the previous form's values in a local
// draft. Only the selected type's payload belongs in the authoritative fact.
func normalizeCompositionPayloads(c *Composition) {
	if c.ClockUnknown {
		c.Clock = ""
	}
	for i := range c.Outcomes {
		o := &c.Outcomes[i]
		if o.Kind != "goal" {
			o.Goal = nil
		}
		if o.Kind != "score_calibration" {
			o.Calibration = nil
		}
		if o.Kind != "substitution" {
			o.Substitution = nil
		}
		if o.Kind != "tactical_state" {
			o.TacticalState = nil
		}
		if o.Kind != "shootout_kick" {
			o.ShootoutKick = nil
		}
		if o.Goal != nil && o.Goal.Assist.State != "known" {
			o.Goal.Assist.Player = nil
		}
	}
}

func validateSinglePlayerActor(actor Actor, team string) error {
	if err := validActor(actor, team); err != nil {
		return err
	}
	if actor.State == "known" && actor.Kind == "player" {
		return nil
	}
	if actor.State == "unknown" && (actor.Kind == "player" || actor.Kind == "unknown") {
		return nil
	}
	return compositionError("此角色需要一名单人球员，未确认时请选择人员待核实")
}

func validateFormalOutcomePayload(o FormalOutcome) error {
	var id, team string
	switch o.Kind {
	case "substitution":
		if o.Substitution == nil {
			return compositionError("换人结果缺少换人内容")
		}
		id, team = o.Substitution.ID, o.Substitution.TeamID
	case "tactical_state":
		if o.TacticalState == nil {
			return compositionError("战术结果缺少战术状态内容")
		}
		id, team = o.TacticalState.ID, o.TacticalState.TeamID
	case "shootout_kick":
		if o.ShootoutKick == nil {
			return compositionError("点球结果缺少主罚尝试内容")
		}
		id, team = o.ShootoutKick.ID, o.ShootoutKick.TeamID
		if o.Ruling != o.ShootoutKick.Ruling {
			return compositionError("点球结果与主罚尝试的判定必须一致")
		}
	default:
		return nil
	}
	if id != o.ID || team != o.TeamID {
		return compositionError("正式结果与详细内容的 ID 和球队必须一致")
	}
	return nil
}
