package relationship

import (
	"testing"
	"time"
)

func TestPresentationStateMachineMapsEventsAndPriorities(t *testing.T) {
	now := time.Date(2026, 12, 1, 20, 0, 0, 0, time.UTC)
	baseAffect := AffectState{Arousal: 0.4, Tension: 0.2, Confidence: 0.7, Engagement: 0.5, UpdatedAt: now}
	tests := []struct {
		name         string
		input        PresentationInput
		wantState    string
		wantExpr     string
		wantMotion   string
		wantVoice    string
		wantHold     int
		wantReturn   string
		maxEnergy    float64
		maxSpeed     float64
	}{
		{
			name: "goal reaction",
			input: PresentationInput{Affect: baseAffect, Actions: []CommunicationAct{ActReact}, Signal: Signal{
				Kind: SignalMatchEvent, Match: &MatchSignal{EventType: "goal", FactStatus: "confirmed"},
			}},
			wantState: PresentationStateReaction, wantExpr: "excited", wantMotion: "cheer", wantVoice: "excited", wantHold: 2600, wantReturn: "decay_to_focus",
		},
		{
			name: "var waiting",
			input: PresentationInput{Affect: baseAffect, Actions: []CommunicationAct{ActReact}, Signal: Signal{
				Kind: SignalMatchEvent, Match: &MatchSignal{EventType: "var_check", FactStatus: "provisional"},
			}},
			wantState: PresentationStateWaiting, wantExpr: "tense", wantMotion: "tense", wantVoice: "tense", wantHold: 2400, wantReturn: "decay_to_focus",
		},
		{
			name: "provisional shot waits",
			input: PresentationInput{Affect: baseAffect, Actions: []CommunicationAct{ActReact}, Signal: Signal{
				Kind: SignalMatchEvent, Match: &MatchSignal{EventType: "shot", FactStatus: "provisional"},
			}},
			wantState: PresentationStateWaiting, wantExpr: "tense", wantMotion: "tense", wantVoice: "tense", wantHold: 2400, wantReturn: "decay_to_focus",
		},
		{
			name: "goal cancelled reaction",
			input: PresentationInput{Affect: baseAffect, Actions: []CommunicationAct{ActReact}, Signal: Signal{
				Kind: SignalMatchEvent, Match: &MatchSignal{EventType: "goal_cancelled", FactStatus: "confirmed"},
			}},
			wantState: PresentationStateReaction, wantExpr: "deflated", wantMotion: "settle", wantVoice: "low_disappointed", wantHold: 2800, wantReturn: "decay_to_focus",
		},
		{
			name: "miss reaction",
			input: PresentationInput{Affect: baseAffect, Actions: []CommunicationAct{ActReact}, Signal: Signal{
				Kind: SignalMatchEvent, Match: &MatchSignal{EventType: "miss", FactStatus: "confirmed"},
			}},
			wantState: PresentationStateReaction, wantExpr: "sad", wantMotion: "miss", wantVoice: "soft", wantHold: 2200, wantReturn: "decay_to_focus",
		},
		{
			name: "red card attention",
			input: PresentationInput{Affect: baseAffect, Actions: []CommunicationAct{ActReact}, Signal: Signal{
				Kind: SignalMatchEvent, Match: &MatchSignal{EventType: "red_card", FactStatus: "confirmed"},
			}},
			wantState: PresentationStateAttention, wantExpr: "tense", wantMotion: "tense", wantVoice: "tense", wantHold: 2200, wantReturn: "decay_to_focus",
		},
		{
			name: "fulltime closing",
			input: PresentationInput{Affect: baseAffect, Actions: []CommunicationAct{ActReact}, Signal: Signal{
				Kind: SignalMatchEvent, Match: &MatchSignal{EventType: "fulltime", FactStatus: "confirmed"},
			}},
			wantState: PresentationStateClosing, wantExpr: "focus", wantMotion: "idle", wantVoice: "calm", wantHold: 2400, wantReturn: "decay_to_idle", maxEnergy: 0.45, maxSpeed: 0.97,
		},
		{
			name: "low intensity attention",
			input: PresentationInput{Affect: baseAffect, Actions: []CommunicationAct{ActReact}, Signal: Signal{
				Kind: SignalMatchEvent, Match: &MatchSignal{EventType: "substitution", FactStatus: "confirmed"},
			}},
			wantState: PresentationStateAttention, wantExpr: "focus", wantMotion: "speak", wantVoice: "calm", wantHold: 1400, wantReturn: "decay_to_focus",
		},
		{
			name: "greeting",
			input: PresentationInput{Affect: baseAffect, Stage: StageFirstMeeting, Actions: []CommunicationAct{ActAcknowledge}, Signal: Signal{
				Kind: SignalSessionOpened,
			}},
			wantState: PresentationStateGreeting, wantExpr: "happy", wantMotion: "hello", wantVoice: "warm", wantHold: 2400, wantReturn: "decay_to_focus", maxEnergy: 0.5,
		},
		{
			name: "dialogue default",
			input: PresentationInput{Affect: baseAffect, Stage: StageFamiliar, Actions: []CommunicationAct{ActAcknowledge}, Signal: Signal{
				Kind: SignalUserTurn, User: &UserSignal{Text: "在吗"},
			}},
			wantState: PresentationStateDialogue, wantExpr: "chat", wantMotion: "speak", wantVoice: "natural", wantHold: 1800, wantReturn: "decay_to_focus",
		},
		{
			name: "dialogue analyze",
			input: PresentationInput{Affect: baseAffect, Stage: StageFamiliar, Actions: []CommunicationAct{ActAnalyze}, Signal: Signal{
				Kind: SignalUserTurn, User: &UserSignal{Text: "他们为什么右路一直被打穿？"},
			}},
			wantState: PresentationStateDialogue, wantExpr: "thinking", wantMotion: "analysis", wantVoice: "calm", wantHold: 1800, wantReturn: "decay_to_focus",
		},
		{
			name: "dialogue tease",
			input: PresentationInput{Affect: baseAffect, Stage: StageWatchBuddy, BanterApproved: true, Actions: []CommunicationAct{ActTease}, Signal: Signal{
				Kind: SignalUserTurn, User: &UserSignal{Text: "是不是又毒奶了？"},
			}},
			wantState: PresentationStateDialogue, wantExpr: "tease", wantMotion: "agree", wantVoice: "warm", wantHold: 1800, wantReturn: "decay_to_focus",
		},
		{
			name: "repair overrides goal",
			input: PresentationInput{Affect: baseAffect, Stage: StageWatchBuddy, RepairActive: true, Actions: []CommunicationAct{ActRepair}, Signal: Signal{
				Kind: SignalMatchEvent, Match: &MatchSignal{EventType: "goal", FactStatus: "confirmed"},
			}},
			wantState: PresentationStateRepair, wantExpr: "low", wantMotion: "idle", wantVoice: "soft", wantHold: 2800, wantReturn: "decay_to_focus", maxEnergy: 0.35, maxSpeed: 0.95,
		},
		{
			name: "quiet beats goal and repair",
			input: PresentationInput{Affect: baseAffect, Stage: StageWatchBuddy, RepairActive: true, Actions: []CommunicationAct{ActSilence}, Signal: Signal{
				Kind: SignalUserTurn, User: &UserSignal{Text: "先别说话，缓会儿"},
			}},
			wantState: PresentationStateQuiet, wantExpr: "low", wantMotion: "idle", wantVoice: "quiet", wantHold: 3200, wantReturn: "decay_to_focus", maxEnergy: 0.2, maxSpeed: 0.95,
		},
		{
			name: "baseline",
			input: PresentationInput{Affect: baseAffect, Actions: []CommunicationAct{ActAcknowledge}, Signal: Signal{Kind: SignalUserTurn, User: &UserSignal{Text: "在吗"}}},
			wantState: PresentationStateDialogue, wantExpr: "chat", wantMotion: "speak", wantVoice: "natural", wantHold: 1800, wantReturn: "decay_to_focus",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			plan := PresentationFor(test.input)
			if plan.State != test.wantState || plan.Expression != test.wantExpr || plan.Motion != test.wantMotion ||
				plan.VoiceStyle != test.wantVoice || plan.HoldMS != test.wantHold || plan.ReturnMode != test.wantReturn {
				t.Fatalf("plan = %+v, want state=%s expr=%s motion=%s voice=%s hold=%d return=%s",
					plan, test.wantState, test.wantExpr, test.wantMotion, test.wantVoice, test.wantHold, test.wantReturn)
			}
			if test.maxEnergy > 0 && plan.VoiceEnergy > test.maxEnergy+1e-9 {
				t.Fatalf("voiceEnergy = %.3f, want <= %.3f", plan.VoiceEnergy, test.maxEnergy)
			}
			if test.maxSpeed > 0 && plan.VoiceSpeed > test.maxSpeed+1e-9 {
				t.Fatalf("voiceSpeed = %.3f, want <= %.3f", plan.VoiceSpeed, test.maxSpeed)
			}
			if plan.VoiceEnergy < 0 || plan.VoiceEnergy > 1 || plan.VoiceSpeed < 0.8 || plan.VoiceSpeed > 1.1 {
				t.Fatalf("plan energy/speed out of bounds: %+v", plan)
			}
		})
	}
}

func TestPresentationBaselineStageAndScheduleModes(t *testing.T) {
	now := time.Date(2026, 12, 1, 20, 0, 0, 0, time.UTC)
	baseline := PresentationFor(PresentationInput{Affect: AffectState{Arousal: 0.4, UpdatedAt: now}})
	if baseline.State != PresentationStateBaseline || baseline.Expression != "focus" || baseline.Motion != "focus" ||
		baseline.VoiceStyle != "natural" || baseline.HoldMS != 1800 || baseline.ReturnMode != "decay_to_focus" {
		t.Fatalf("baseline presentation = %+v", baseline)
	}

	firstMeeting := PresentationFor(PresentationInput{
		Affect: AffectState{Arousal: 1, UpdatedAt: now}, Stage: StageFirstMeeting,
		Actions: []CommunicationAct{ActAcknowledge}, Signal: Signal{Kind: SignalSessionOpened},
	})
	if firstMeeting.VoiceEnergy > 0.5 || firstMeeting.VoiceSpeed > 0.98 {
		t.Fatalf("first meeting should stay restrained: %+v", firstMeeting)
	}

	noBanter := PresentationFor(PresentationInput{
		Affect: AffectState{Arousal: 0.4, UpdatedAt: now}, Stage: StageFamiliar,
		Actions: []CommunicationAct{ActTease}, Signal: Signal{Kind: SignalUserTurn, User: &UserSignal{Text: "是吧"}},
	})
	if noBanter.Expression != "chat" || noBanter.Motion != "speak" {
		t.Fatalf("tease without banter permission should fall back to dialogue: %+v", noBanter)
	}

	schedule := PresentationFor(PresentationInput{
		Purpose: "schedule_lookup",
		Affect:  AffectState{Arousal: 0.4, UpdatedAt: now},
		Actions: []CommunicationAct{ActAcknowledge},
		Signal:  Signal{Kind: SignalUserTurn, User: &UserSignal{Text: "在吗"}},
	})
	if schedule.State != PresentationStateDialogue || schedule.Expression != "focus" || schedule.Motion != "speak" ||
		schedule.VoiceStyle != "calm" || schedule.HoldMS != 1400 || schedule.ReturnMode != "watching" {
		t.Fatalf("schedule lookup presentation = %+v", schedule)
	}

	highArousal := PresentationFor(PresentationInput{
		Affect: AffectState{Arousal: 1, UpdatedAt: now}, Stage: StageWatchBuddy,
		Actions: []CommunicationAct{ActReact}, Signal: Signal{Kind: SignalMatchEvent, Match: &MatchSignal{EventType: "goal", FactStatus: "confirmed"}},
	})
	lowArousal := PresentationFor(PresentationInput{
		Affect: AffectState{Arousal: 0, UpdatedAt: now}, Stage: StageWatchBuddy,
		Actions: []CommunicationAct{ActReact}, Signal: Signal{Kind: SignalMatchEvent, Match: &MatchSignal{EventType: "goal", FactStatus: "confirmed"}},
	})
	if highArousal.VoiceEnergy <= lowArousal.VoiceEnergy || highArousal.VoiceSpeed <= lowArousal.VoiceSpeed {
		t.Fatalf("affect should modulate energy/speed: high=%+v low=%+v", highArousal, lowArousal)
	}
}

func TestPresentationWaitsForRevokedFactAndOutputDisabledStayCompatible(t *testing.T) {
	revoked := PresentationFor(PresentationInput{
		Actions: []CommunicationAct{ActReact},
		Signal:  Signal{Kind: SignalMatchEvent, Match: &MatchSignal{EventType: "goal", FactStatus: "revoked"}},
	})
	if revoked.State != PresentationStateWaiting || revoked.Expression != "tense" {
		t.Fatalf("revoked fact presentation = %+v, want waiting", revoked)
	}
	muted := PresentationFor(PresentationInput{
		Actions: []CommunicationAct{ActSilence},
		Signal:  Signal{Kind: SignalMatchEvent, Match: &MatchSignal{EventType: "goal", OutputAllowed: false}},
	})
	if muted.State != PresentationStateReaction || muted.Expression != "excited" {
		t.Fatalf("muted event internal state changed: %+v", muted)
	}
}

func TestPresentationForIsDeterministic(t *testing.T) {
	now := time.Date(2026, 12, 1, 20, 0, 0, 0, time.UTC)
	input := PresentationInput{
		Affect: AffectState{Valence: 0.5, Arousal: 0.8, Tension: 0.6, Confidence: 0.4, Engagement: 0.6, UpdatedAt: now},
		Stage:  StageWatchBuddy,
		Actions: []CommunicationAct{ActReact},
		Signal:  Signal{Kind: SignalMatchEvent, Match: &MatchSignal{EventType: "goal", FactStatus: "confirmed"}},
	}
	first := PresentationFor(input)
	second := PresentationFor(input)
	if first.State != second.State || first.Expression != second.Expression || first.Motion != second.Motion ||
		first.VoiceStyle != second.VoiceStyle || first.VoiceEnergy != second.VoiceEnergy || first.VoiceSpeed != second.VoiceSpeed ||
		first.HoldMS != second.HoldMS || first.ReturnMode != second.ReturnMode {
		t.Fatalf("non-deterministic presentation: first=%+v second=%+v", first, second)
	}
}

func TestPresentationWaitsForUnverifiedUserClaim(t *testing.T) {
	plan := PresentationFor(PresentationInput{
		Actions: []CommunicationAct{ActReact, ActDisagree},
		Signal: Signal{
			Kind: SignalUserTurn, User: &UserSignal{Text: "百分百点球，裁判瞎了"},
			Grounding: GroundedContent{Intent: "match_fact_claim", FactMode: FactModeUnverified},
		},
	})
	if plan.State != PresentationStateWaiting || plan.Expression != "tense" || plan.Motion != "tense" {
		t.Fatalf("unverified claim presentation = %+v, want waiting/tense", plan)
	}
}
