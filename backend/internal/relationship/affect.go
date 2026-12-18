package relationship

import (
	"math"
	"strings"
	"time"
)

const (
	affectBaselineValence    = 0.0
	affectBaselineArousal    = 0.2
	affectBaselineTension    = 0.1
	affectBaselineConfidence = 0.6
	affectBaselineEngagement = 0.4
	userAffectDeltaCap       = 0.25
)

func matchAffectDelta(eventType string) AffectDelta {
	switch strings.TrimSpace(eventType) {
	case "goal":
		return AffectDelta{Valence: 0.8, Arousal: 0.8, Tension: 0.1, Confidence: 0.3, Engagement: 0.4}
	case "var_check", "var_result":
		return AffectDelta{Arousal: 0.1, Tension: 0.6, Confidence: -0.5, Engagement: 0.2}
	case "goal_cancelled":
		return AffectDelta{Valence: -1.2, Arousal: -0.25, Tension: -0.2, Confidence: 0.3}
	case "shot_missed", "miss":
		return AffectDelta{Valence: -0.2, Arousal: 0.15, Tension: 0.1}
	case "big_chance", "penalty_awarded":
		return AffectDelta{Arousal: 0.25, Tension: 0.3, Engagement: 0.2}
	case "shot", "save":
		return AffectDelta{Arousal: 0.1, Tension: 0.1, Engagement: 0.05}
	case "red_card":
		return AffectDelta{Arousal: 0.3, Tension: 0.3, Confidence: -0.1, Engagement: 0.2}
	case "yellow_card":
		return AffectDelta{Arousal: 0.1, Tension: 0.1}
	case "score_correction":
		return AffectDelta{Valence: -0.3, Tension: 0.1, Confidence: -0.2}
	case "halftime":
		return AffectDelta{Arousal: -0.15, Tension: -0.2}
	case "fulltime", "full_time", "finished", "match_end":
		return AffectDelta{Valence: -0.1, Arousal: -0.25, Tension: -0.3, Confidence: 0.1, Engagement: -0.1}
	case "foul", "substitution", "pressure", "tactical_shift", "injury", "kickoff", "match_start":
		return AffectDelta{Arousal: 0.05, Tension: 0.05, Engagement: 0.05}
	default:
		return AffectDelta{}
	}
}

func updateAffect(state *AffectState, event MatchSignal, now time.Time) *AffectTransition {
	if !matchAffectEligible(event) {
		return applyAffectDelta(state, now, AffectDelta{}, event.EventType, "match_unconfirmed")
	}
	return applyAffectDelta(state, now, matchAffectDelta(event.EventType), event.EventType, "match")
}

func matchAffectEligible(event MatchSignal) bool {
	status := strings.ToLower(strings.TrimSpace(event.FactStatus))
	if status == "" {
		return true
	}
	return status == "confirmed" || status == "reconciled"
}

func updateAffectSessionOpened(state *AffectState, now time.Time) *AffectTransition {
	return applyAffectDelta(state, now, AffectDelta{}, "session_opened", "session")
}

func updateAffectUserTurn(state *AffectState, cues []UserCue, intent string, repairFeedback, profanityBoundary, explicitBoundary, personalInsult, unverified bool, now time.Time) *AffectTransition {
	delta := AffectDelta{}
	var triggers []string
	for _, cue := range cues {
		switch cue.Kind {
		case CueAcceptedJudgment:
			delta.add(0.1, 0, 0, 0.15, 0.1)
			triggers = append(triggers, string(cue.Kind))
		case CueAcceptedInitiative:
			delta.add(0, 0, 0, 0.05, 0.2)
			triggers = append(triggers, string(cue.Kind))
		case CueBanterAllowed:
			delta.add(0.1, 0, 0, 0, 0.1)
			triggers = append(triggers, string(cue.Kind))
		case CueBanterDenied:
			delta.add(0, 0, 0.1, 0, -0.1)
			triggers = append(triggers, string(cue.Kind))
		case CueStablePreference, CueContinuedThread, CueOpenThreadReady:
			delta.add(0.05, 0, 0, 0, 0.1)
			triggers = append(triggers, string(cue.Kind))
		case CueSharedMomentRecalled:
			delta.add(0.1, 0, 0, 0, 0.1)
			triggers = append(triggers, string(cue.Kind))
		case CueOpinionConflict:
			delta.add(0, 0, 0.15, 0, 0.05)
			triggers = append(triggers, string(cue.Kind))
		case CueNeedsSilence:
			delta.add(0, -0.2, -0.1, 0, -0.25)
			triggers = append(triggers, string(cue.Kind))
		}
	}
	if repairFeedback {
		delta.add(-0.1, 0, 0.1, 0, -0.15)
		triggers = append(triggers, "repair_feedback")
	}
	if profanityBoundary {
		delta.add(0, 0, 0.05, 0, -0.05)
		triggers = append(triggers, "profanity_boundary")
	}
	if explicitBoundary {
		delta.add(0, 0, 0.05, 0, -0.05)
		triggers = append(triggers, "explicit_boundary")
	}
	if personalInsult {
		delta.add(0, 0, 0.15, 0, 0.05)
		triggers = append(triggers, "personal_insult_rejected")
	}
	if unverified {
		delta.add(0, 0, 0.1, -0.15, 0)
		triggers = append(triggers, "unverified_fact_requires_reserve")
	}
	switch strings.TrimSpace(intent) {
	case "emotion_reaction":
		delta.add(0, 0, 0.05, 0, 0.1)
		triggers = append(triggers, "emotion_reaction")
	case "personal_share":
		delta.add(0.1, 0, 0, 0, 0.15)
		triggers = append(triggers, "personal_share")
	}
	delta = delta.capped(userAffectDeltaCap)
	trigger := "user_turn"
	if len(triggers) > 0 {
		trigger = strings.Join(triggers, "+")
	}
	return applyAffectDelta(state, now, delta, trigger, "user")
}

func applyAffectDelta(state *AffectState, now time.Time, delta AffectDelta, trigger, source string) *AffectTransition {
	ensureAffect(state, now)
	before := *state
	var elapsed time.Duration
	decayed := false
	if !state.UpdatedAt.IsZero() && now.After(state.UpdatedAt) {
		elapsed = now.Sub(state.UpdatedAt)
		decayAffect(state, now)
		decayed = true
	}
	state.Valence = clamp(state.Valence+delta.Valence, -1, 1)
	state.Arousal = clamp(state.Arousal+delta.Arousal, 0, 1)
	state.Tension = clamp(state.Tension+delta.Tension, 0, 1)
	state.Confidence = clamp(state.Confidence+delta.Confidence, 0, 1)
	state.Engagement = clamp(state.Engagement+delta.Engagement, 0, 1)
	state.UpdatedAt = now.UTC()
	return &AffectTransition{
		Before:    before,
		After:     *state,
		Deltas:    delta,
		Trigger:   strings.TrimSpace(trigger),
		Source:    strings.TrimSpace(source),
		Decayed:   decayed,
		ElapsedMS: elapsed.Milliseconds(),
	}
}

func (delta *AffectDelta) add(valence, arousal, tension, confidence, engagement float64) {
	delta.Valence += valence
	delta.Arousal += arousal
	delta.Tension += tension
	delta.Confidence += confidence
	delta.Engagement += engagement
}

func (delta AffectDelta) capped(max float64) AffectDelta {
	return AffectDelta{
		Valence:    clamp(delta.Valence, -max, max),
		Arousal:    clamp(delta.Arousal, -max, max),
		Tension:    clamp(delta.Tension, -max, max),
		Confidence: clamp(delta.Confidence, -max, max),
		Engagement: clamp(delta.Engagement, -max, max),
	}
}

func ensureAffect(state *AffectState, now time.Time) {
	if !state.UpdatedAt.IsZero() {
		return
	}
	state.Valence = affectBaselineValence
	state.Arousal = affectBaselineArousal
	state.Tension = affectBaselineTension
	state.Confidence = affectBaselineConfidence
	state.Engagement = affectBaselineEngagement
	state.UpdatedAt = now.UTC()
}

func decayAffect(state *AffectState, now time.Time) {
	if state.UpdatedAt.IsZero() || !now.After(state.UpdatedAt) {
		return
	}
	elapsed := now.Sub(state.UpdatedAt)
	state.Valence = decayTo(state.Valence, affectBaselineValence, elapsed, 10*time.Minute)
	state.Arousal = decayTo(state.Arousal, affectBaselineArousal, elapsed, 90*time.Second)
	state.Tension = decayTo(state.Tension, affectBaselineTension, elapsed, 2*time.Minute)
	state.Confidence = decayTo(state.Confidence, affectBaselineConfidence, elapsed, 2*time.Minute)
	state.Engagement = decayTo(state.Engagement, affectBaselineEngagement, elapsed, 10*time.Minute)
}

func decayTo(value, baseline float64, elapsed, decay time.Duration) float64 {
	return baseline + (value-baseline)*math.Exp(-float64(elapsed)/float64(decay))
}

func containsQuietRequest(text string) bool {
	return strings.Contains(text, "不想分析") || strings.Contains(text, "缓会儿") || strings.Contains(text, "先别说话")
}

func clamp(value, minimum, maximum float64) float64 {
	if value < minimum {
		return minimum
	}
	if value > maximum {
		return maximum
	}
	return value
}
