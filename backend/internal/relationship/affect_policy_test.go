package relationship

import (
	"context"
	"encoding/json"
	"math"
	"testing"
	"time"
)

func almostEqual(left, right float64) bool {
	return math.Abs(left-right) < 1e-9
}

func TestMatchAffectDeltaCoversConfirmedEventTypes(t *testing.T) {
	now := time.Date(2026, 12, 1, 20, 0, 0, 0, time.UTC)
	tests := []struct {
		eventType string
		want      AffectDelta
	}{
		{eventType: "goal", want: AffectDelta{Valence: 0.8, Arousal: 0.8, Tension: 0.1, Confidence: 0.3, Engagement: 0.4}},
		{eventType: "var_check", want: AffectDelta{Arousal: 0.1, Tension: 0.6, Confidence: -0.5, Engagement: 0.2}},
		{eventType: "var_result", want: AffectDelta{Arousal: 0.1, Tension: 0.6, Confidence: -0.5, Engagement: 0.2}},
		{eventType: "goal_cancelled", want: AffectDelta{Valence: -1.2, Arousal: -0.25, Tension: -0.2, Confidence: 0.3}},
		{eventType: "miss", want: AffectDelta{Valence: -0.2, Arousal: 0.15, Tension: 0.1}},
		{eventType: "red_card", want: AffectDelta{Arousal: 0.3, Tension: 0.3, Confidence: -0.1, Engagement: 0.2}},
		{eventType: "yellow_card", want: AffectDelta{Arousal: 0.1, Tension: 0.1}},
		{eventType: "fulltime", want: AffectDelta{Valence: -0.1, Arousal: -0.25, Tension: -0.3, Confidence: 0.1, Engagement: -0.1}},
		{eventType: "unknown_event", want: AffectDelta{}},
	}
	for _, test := range tests {
		t.Run(test.eventType, func(t *testing.T) {
			var state AffectState
			transition := updateAffect(&state, MatchSignal{EventType: test.eventType}, now)
			if transition == nil {
				t.Fatal("expected affect transition")
			}
			if transition.Source != "match" || transition.Trigger != test.eventType {
				t.Fatalf("transition source/trigger = %q/%q", transition.Source, transition.Trigger)
			}
			got := transition.Deltas
			if !almostEqual(got.Valence, test.want.Valence) || !almostEqual(got.Arousal, test.want.Arousal) ||
				!almostEqual(got.Tension, test.want.Tension) || !almostEqual(got.Confidence, test.want.Confidence) ||
				!almostEqual(got.Engagement, test.want.Engagement) {
				t.Fatalf("delta = %+v, want %+v", got, test.want)
			}
		})
	}
}

func TestAffectDecaysToBaselineAndClamps(t *testing.T) {
	now := time.Date(2026, 12, 1, 20, 0, 0, 0, time.UTC)
	state := AffectState{
		Valence: 0.9, Arousal: 0.9, Tension: 0.9, Confidence: 0.1, Engagement: 0.9,
		UpdatedAt: now,
	}
	transition := updateAffect(&state, MatchSignal{EventType: "goal"}, now.Add(10*time.Minute))
	if transition == nil || !transition.Decayed || transition.ElapsedMS <= 0 {
		t.Fatalf("transition = %+v, want decay metadata", transition)
	}
	if transition.Before.Valence != 0.9 || transition.After.Valence > 1 || transition.After.Arousal > 1 {
		t.Fatalf("transition values out of range: %+v", transition)
	}
	if state.Arousal <= 0.8 || state.Valence <= 0.5 {
		t.Fatalf("goal delta should still lift state after decay: %+v", state)
	}
	// A long elapsed time should bring state close to baseline before applying a no-op event.
	state = AffectState{Valence: 1, Arousal: 1, Tension: 1, Confidence: 0, Engagement: 1, UpdatedAt: now}
	updateAffect(&state, MatchSignal{EventType: "unknown"}, now.Add(24*time.Hour))
	if math.Abs(state.Valence) > 0.01 || math.Abs(state.Arousal-affectBaselineArousal) > 0.01 ||
		math.Abs(state.Tension-affectBaselineTension) > 0.01 || math.Abs(state.Confidence-affectBaselineConfidence) > 0.01 ||
		math.Abs(state.Engagement-affectBaselineEngagement) > 0.01 {
		t.Fatalf("state did not decay to baseline: %+v", state)
	}
}

func TestUserTurnAffectDeltaUsesExplicitSignalsAndDoesNotMirror(t *testing.T) {
	now := time.Date(2026, 12, 1, 20, 0, 0, 0, time.UTC)
	var state AffectState
	accepted := updateAffectUserTurn(&state, []UserCue{{Kind: CueAcceptedJudgment}}, "smalltalk", false, false, false, false, false, now)
	if accepted == nil || accepted.Source != "user" || accepted.Deltas.Confidence <= 0 || accepted.Deltas.Engagement <= 0 {
		t.Fatalf("accepted judgment transition = %+v", accepted)
	}
	if accepted.Deltas.Confidence > userAffectDeltaCap || accepted.Deltas.Valence > userAffectDeltaCap {
		t.Fatalf("user delta not capped: %+v", accepted.Deltas)
	}

	var angry AffectState
	angryTransition := updateAffectUserTurn(&angry, nil, "emotion_reaction", false, false, false, false, false, now)
	if angryTransition.Deltas.Valence != 0 {
		t.Fatalf("user emotion must not mirror valence: %+v", angryTransition.Deltas)
	}
	if angryTransition.Deltas.Engagement <= 0 || angryTransition.Deltas.Engagement > 0.25 {
		t.Fatalf("emotion reaction engagement delta = %+v", angryTransition.Deltas)
	}

	var quiet AffectState
	quietTransition := updateAffectUserTurn(&quiet, []UserCue{{Kind: CueNeedsSilence}}, "smalltalk", false, false, false, false, false, now)
	if quietTransition.Deltas.Engagement >= 0 || quietTransition.Deltas.Arousal >= 0 {
		t.Fatalf("quiet request should lower engagement/arousal: %+v", quietTransition.Deltas)
	}

	var repair AffectState
	repairTransition := updateAffectUserTurn(&repair, []UserCue{{Kind: CueBanterDenied}}, "smalltalk", true, false, false, false, false, now)
	if repairTransition.Deltas.Engagement >= 0 || repairTransition.Deltas.Tension <= 0 {
		t.Fatalf("repair feedback delta = %+v", repairTransition.Deltas)
	}
}

func TestEpisodeOnlySignalSkipsAffectUpdate(t *testing.T) {
	repository := NewMemoryRepository()
	director := NewDirector(repository)
	now := time.Date(2026, 12, 1, 20, 0, 0, 0, time.UTC)
	decision, err := director.Apply(context.Background(), Signal{
		ID: "episode-only", Kind: SignalMatchEvent, UserID: "user-1", MatchID: "match-1", OccurredAt: now,
		Match: &MatchSignal{EventID: "goal-1", EventType: "goal", EpisodeOnly: true},
	})
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if decision.AffectTransition != nil {
		t.Fatalf("episode-only transition = %+v, want nil", decision.AffectTransition)
	}
	state, err := repository.Load(context.Background(), "user-1", "match-1")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !state.Match.Affect.UpdatedAt.IsZero() || state.Match.Affect.Arousal != 0 {
		t.Fatalf("episode-only changed affect: %+v", state.Match.Affect)
	}
}

func TestDirectorRecordsAffectTransitionAndRetryIsIdempotent(t *testing.T) {
	repository := NewMemoryRepository()
	director := NewDirector(repository)
	now := time.Date(2026, 12, 1, 20, 0, 0, 0, time.UTC)
	signal := Signal{
		ID: "goal-transition", Kind: SignalMatchEvent, UserID: "user-1", MatchID: "match-1", OccurredAt: now,
		Match: &MatchSignal{EventID: "goal-1", EventType: "goal", Intensity: 5, OutputAllowed: true, Critical: true},
	}
	first, err := director.Apply(context.Background(), signal)
	if err != nil {
		t.Fatalf("first Apply: %v", err)
	}
	if first.AffectTransition == nil || first.AffectTransition.Before.Valence != 0 || first.AffectTransition.After.Valence <= 0.5 {
		t.Fatalf("first transition = %+v", first.AffectTransition)
	}
	retried, err := director.Apply(context.Background(), signal)
	if err != nil {
		t.Fatalf("retry Apply: %v", err)
	}
	if retried.AffectTransition == nil || !almostEqual(retried.AffectTransition.After.Valence, first.AffectTransition.After.Valence) {
		t.Fatalf("retry transition = %+v, want same as %+v", retried.AffectTransition, first.AffectTransition)
	}
	state, err := repository.Load(context.Background(), "user-1", "match-1")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !almostEqual(state.Match.Affect.Valence, first.AffectTransition.After.Valence) {
		t.Fatalf("retry double-applied affect: state=%+v transition=%+v", state.Match.Affect, first.AffectTransition)
	}
}

func TestUnconfirmedOrConflictMatchFactsDoNotUpdateAffect(t *testing.T) {
	now := time.Date(2026, 12, 1, 20, 0, 0, 0, time.UTC)
	for _, status := range []string{"provisional", "conflict", "revoked"} {
		var state AffectState
		transition := updateAffect(&state, MatchSignal{EventType: "goal", FactStatus: status}, now)
		if transition == nil {
			t.Fatalf("status %s: expected transition", status)
		}
		if transition.Deltas != (AffectDelta{}) || transition.Source != "match_unconfirmed" {
			t.Fatalf("status %s applied affect delta: %+v", status, transition)
		}
		if state.Valence != 0 || state.Arousal != affectBaselineArousal {
			t.Fatalf("status %s changed affect state: %+v", status, state)
		}
	}
	var confirmed AffectState
	transition := updateAffect(&confirmed, MatchSignal{EventType: "goal", FactStatus: "confirmed"}, now)
	if transition == nil || transition.Deltas.Valence <= 0.5 || confirmed.Valence <= 0.5 {
		t.Fatalf("confirmed goal did not update affect: %+v %+v", transition, confirmed)
	}
}

func TestAffectIsScopedPerMatch(t *testing.T) {
	director := NewDirector(NewMemoryRepository())
	now := time.Date(2026, 12, 1, 20, 0, 0, 0, time.UTC)
	if _, err := director.Apply(context.Background(), Signal{
		ID: "goal-match-1", Kind: SignalMatchEvent, UserID: "user-1", MatchID: "match-1", OccurredAt: now,
		Match: &MatchSignal{EventID: "goal-1", EventType: "goal", Intensity: 5, OutputAllowed: true},
	}); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	other, err := director.Apply(context.Background(), Signal{
		ID: "turn-match-2", Kind: SignalUserTurn, UserID: "user-1", MatchID: "match-2", OccurredAt: now,
		User: &UserSignal{Text: "在吗"},
	})
	if err != nil {
		t.Fatalf("Apply match-2: %v", err)
	}
	if other.Presentation.Affect.Valence > 0.2 {
		t.Fatalf("match-2 inherited match-1 affect: %+v", other.Presentation.Affect)
	}
}

func TestHighTensionPolicyCapsLengthAndSuppressesAskAndTease(t *testing.T) {
	now := time.Date(2026, 12, 1, 20, 0, 0, 0, time.UTC)
	familiar := RelationshipState{Stage: StageFamiliar, Preferences: RelationshipPreferences{ProfanityEnabled: true}}
	highTension := MatchCompanionState{Affect: AffectState{Arousal: 0.4, Tension: 0.85, Confidence: 0.25, Engagement: 0.5, UpdatedAt: now}}
	signal := Signal{
		ID: "pref-high-tension", Kind: SignalUserTurn, OccurredAt: now,
		User: &UserSignal{Text: "我支持利物浦", Cues: []UserCue{{Kind: CueStablePreference}}},
	}
	actions, _, _ := applyPolicyWithAffect(&StateBundle{Relationship: familiar, Match: highTension}, signal, now)
	if hasAction(actions, ActAsk) {
		t.Fatalf("actions = %v, want ask suppressed under high tension", actions)
	}

	state := StateBundle{Relationship: familiar, Match: MatchCompanionState{Affect: AffectState{Arousal: 0.4, Tension: 0.85, Confidence: 0.25, Engagement: 0.5, UpdatedAt: now}}}
	actions, _, _ = applyPolicyWithAffect(&state, signal, now)
	policy := contentPolicyFor(signal, actions, state.Relationship, state.Match)
	if policy.MaxCharacters > 56 || policy.QuestionAllowed {
		t.Fatalf("policy = %+v, want capped characters and no question", policy)
	}
	if policy.Tone != "reserved" || policy.HedgeLevel != "mild" || policy.Stance != "independent" {
		t.Fatalf("policy tone/stance/hedge = %+v", policy)
	}

	banterSignal := Signal{
		ID: "banter-high-tension", Kind: SignalUserTurn, UserID: "user-1", MatchID: "match-1", OccurredAt: now,
		User: &UserSignal{Text: "是不是又毒奶了？", Cues: []UserCue{{Kind: CueBanterAllowed, Scope: "prediction"}}},
	}
	banterState := StateBundle{Relationship: RelationshipState{Stage: StageWatchBuddy}, Match: MatchCompanionState{Affect: AffectState{Arousal: 0.4, Tension: 0.85, Confidence: 0.5, Engagement: 0.5, UpdatedAt: now}}}
	banterActions, _, _ := applyPolicyWithAffect(&banterState, banterSignal, now)
	if hasAction(banterActions, ActTease) {
		t.Fatalf("actions = %v, want tease suppressed under high tension", banterActions)
	}
}

func TestDecisionJSONKeepsAffectTransitionAndReadsLegacyTraces(t *testing.T) {
	decision := Decision{
		ID:      "decision-json",
		Actions: []CommunicationAct{ActReact},
		AffectTransition: &AffectTransition{
			Before:  AffectState{Valence: 0, Arousal: 0.2},
			After:   AffectState{Valence: 0.8, Arousal: 1},
			Deltas:  AffectDelta{Valence: 0.8, Arousal: 0.8},
			Trigger: "goal", Source: "match", Decayed: true, ElapsedMS: 20,
		},
		Speech: &SpeechPlan{Content: ContentPolicy{Goal: "react", Tone: "playful", Stance: "independent", HedgeLevel: "none"}},
	}
	raw, err := json.Marshal(decision)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	var decoded Decision
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if decoded.AffectTransition == nil || decoded.AffectTransition.Trigger != "goal" ||
		decoded.AffectTransition.After.Valence != 0.8 || decoded.Speech == nil ||
		decoded.Speech.Content.Tone != "playful" || decoded.Speech.Content.Stance != "independent" {
		t.Fatalf("round-trip decision = %+v", decoded)
	}
	var legacy Decision
	if err := json.Unmarshal([]byte(`{"id":"legacy","actions":["ack"],"presentation":{"expression":"focus"},"speech":{"content":{"goal":"ack"}}}`), &legacy); err != nil {
		t.Fatalf("legacy decode: %v", err)
	}
	if legacy.AffectTransition != nil || legacy.Speech == nil || legacy.Speech.Content.Tone != "" {
		t.Fatalf("legacy decision = %+v", legacy)
	}
}

func TestContentPolicyStanceAndRepairRules(t *testing.T) {
	opinion := Signal{ID: "opinion", Kind: SignalUserTurn, Grounding: GroundedContent{Intent: "smalltalk", FactMode: FactModeNone}}
	policy := contentPolicyFor(opinion, []CommunicationAct{ActDisagree, ActOpinion}, RelationshipState{Stage: StageWatchBuddy}, MatchCompanionState{Affect: AffectState{Confidence: 0.6}})
	if policy.Stance != "reserve" || policy.Tone != "reserved" {
		t.Fatalf("opinion policy = %+v, want reserve/reserved", policy)
	}

	correct := Signal{ID: "correct", Kind: SignalUserTurn, Grounding: GroundedContent{Intent: "match_fact_claim", FactMode: FactModeDeterministic}}
	policy = contentPolicyFor(correct, []CommunicationAct{ActTease, ActDisagree}, RelationshipState{Stage: StageFamiliar}, MatchCompanionState{Affect: AffectState{Confidence: 0.6}})
	if policy.Stance != "correct" {
		t.Fatalf("correction policy stance = %q, want correct", policy.Stance)
	}

	repairState := RelationshipState{Stage: StageOldBallmate, Preferences: RelationshipPreferences{ProfanityEnabled: true}, Repair: RepairState{Active: true}}
	policy = contentPolicyFor(opinion, []CommunicationAct{ActAcknowledge}, repairState, MatchCompanionState{Affect: AffectState{Arousal: 1, Tension: 0.9, Confidence: 0.2, Engagement: 0.1}})
	if policy.Tone != "low_key" || policy.MaxCharacters != 40 || policy.MaxSentences != 2 || policy.ProfanityLevel != "none" {
		t.Fatalf("repair policy = %+v, want low_key short override", policy)
	}
}
