package relationship

import "strings"

const (
	PresentationStateBaseline  = "baseline"
	PresentationStateAttention = "attention"
	PresentationStateReaction  = "reaction"
	PresentationStateWaiting   = "waiting"
	PresentationStateDialogue  = "dialogue"
	PresentationStateRepair    = "repair"
	PresentationStateQuiet     = "quiet"
	PresentationStateClosing   = "closing"
	PresentationStateGreeting  = "greeting"
)

// PresentationInput is the complete deterministic input for deriving a
// presentation plan from affect, relationship stage, actions and fact state.
type PresentationInput struct {
	Affect         AffectState
	Stage          RelationshipStage
	RepairActive   bool
	BanterApproved bool
	Purpose        string
	Actions        []CommunicationAct
	Signal         Signal
}

// PresentationFor derives a presentation plan from a single deterministic
// state machine. Priority is fixed: quiet/repair > waiting > greeting/dialogue
// > match reaction/attention > closing > baseline.
func PresentationFor(input PresentationInput) PresentationPlan {
	plan := PresentationPlan{
		Affect:      input.Affect,
		State:       PresentationStateBaseline,
		Expression:  "focus",
		Motion:      "focus",
		VoiceStyle:  "natural",
		VoiceEnergy: clamp(0.35+input.Affect.Arousal*0.55, 0, 1),
		VoiceSpeed:  clamp(0.9+input.Affect.Arousal*0.15, 0.9, 1.1),
		HoldMS:      1800,
		ReturnMode:  "decay_to_focus",
	}
	apply := func(state, expression, motion, voiceStyle string, holdMS int, returnMode string) {
		plan.State = state
		plan.Expression = expression
		plan.Motion = motion
		plan.VoiceStyle = voiceStyle
		plan.HoldMS = holdMS
		plan.ReturnMode = returnMode
	}

	signal := input.Signal
	if signal.User != nil && (hasCue(signal.User.Cues, CueNeedsSilence) || containsQuietRequest(signal.User.Text)) {
		apply(PresentationStateQuiet, "low", "idle", "quiet", 3200, "decay_to_focus")
		plan.VoiceEnergy = 0.2
		plan.VoiceSpeed = clamp(plan.VoiceSpeed, 0.9, 0.95)
		return plan
	}
	if input.RepairActive || hasAction(input.Actions, ActRepair) {
		apply(PresentationStateRepair, "low", "idle", "soft", 2800, "decay_to_focus")
		plan.VoiceEnergy = clamp(plan.VoiceEnergy, 0, 0.35)
		plan.VoiceSpeed = clamp(plan.VoiceSpeed, 0.9, 0.95)
		return plan
	}
	if waitingForFactConfirmation(signal) {
		apply(PresentationStateWaiting, "tense", "tense", "tense", 2400, "decay_to_focus")
		plan.VoiceEnergy = clamp(plan.VoiceEnergy, 0.25, 0.55)
		return plan
	}
	if signal.Kind == SignalSessionOpened {
		apply(PresentationStateGreeting, "happy", "hello", "warm", 2400, "decay_to_focus")
		plan.VoiceEnergy = 0.45
		if input.Stage == StageFirstMeeting || input.Stage == "" {
			plan.VoiceEnergy = minFloat(plan.VoiceEnergy, 0.5)
			plan.VoiceSpeed = minFloat(plan.VoiceSpeed, 0.98)
		}
		return plan
	}
	if signal.Kind == SignalUserTurn && !hasAction(input.Actions, ActSilence) {
		if input.Purpose == "schedule_lookup" {
			apply(PresentationStateDialogue, "focus", "speak", "calm", 1400, "watching")
			return plan
		}
		switch {
		case hasAction(input.Actions, ActAnalyze):
			apply(PresentationStateDialogue, "thinking", "analysis", "calm", 1800, "decay_to_focus")
		case hasAction(input.Actions, ActTease) && input.BanterApproved && stageAtLeast(input.Stage, StageWatchBuddy):
			apply(PresentationStateDialogue, "tease", "agree", "warm", 1800, "decay_to_focus")
		case hasAction(input.Actions, ActRecall):
			apply(PresentationStateDialogue, "chat", "agree", "natural", 1800, "decay_to_focus")
		default:
			apply(PresentationStateDialogue, "chat", "speak", "natural", 1800, "decay_to_focus")
		}
		if input.Stage == StageFirstMeeting || input.Stage == "" {
			plan.VoiceEnergy = minFloat(plan.VoiceEnergy, 0.5)
			plan.VoiceSpeed = minFloat(plan.VoiceSpeed, 0.98)
		}
		return plan
	}
	if signal.Match != nil {
		presentationForMatchEvent(&plan, signal.Match, apply)
	}
	return plan
}

func presentationForMatchEvent(plan *PresentationPlan, match *MatchSignal, apply func(state, expression, motion, voiceStyle string, holdMS int, returnMode string)) {
	eventType := strings.TrimSpace(match.EventType)
	switch eventType {
	case "goal":
		apply(PresentationStateReaction, "excited", "cheer", "excited", 2600, "decay_to_focus")
	case "goal_cancelled", "score_correction":
		apply(PresentationStateReaction, "deflated", "settle", "low_disappointed", 2800, "decay_to_focus")
	case "shot_missed", "miss":
		apply(PresentationStateReaction, "sad", "miss", "soft", 2200, "decay_to_focus")
	case "red_card", "penalty_awarded", "big_chance":
		apply(PresentationStateAttention, "tense", "tense", "tense", 2200, "decay_to_focus")
	case "halftime", "fulltime", "full_time", "finished", "match_end":
		apply(PresentationStateClosing, "focus", "idle", "calm", 2400, "decay_to_idle")
		plan.VoiceEnergy = minFloat(plan.VoiceEnergy, 0.45)
		plan.VoiceSpeed = clamp(plan.VoiceSpeed, 0.9, 0.97)
	default:
		apply(PresentationStateAttention, "focus", "speak", "calm", 1400, "decay_to_focus")
	}
}

func waitingForFactConfirmation(signal Signal) bool {
	if signal.Grounding.FactMode == FactModeUnverified {
		return true
	}
	if signal.Match == nil {
		return false
	}
	switch strings.TrimSpace(signal.Match.EventType) {
	case "var_check", "var_result":
		return true
	}
	status := strings.ToLower(strings.TrimSpace(signal.Match.FactStatus))
	return status == "provisional" || status == "conflict" || status == "revoked"
}

func minFloat(value, limit float64) float64 {
	if value > limit {
		return limit
	}
	return value
}
