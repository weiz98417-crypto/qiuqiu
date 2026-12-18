package evals

import (
	"testing"

	"qiuqiu/internal/relationship"
)

func floatPointer(value float64) *float64 { return &value }
func intPointer(value int) *int           { return &value }
func boolPointer(value bool) *bool        { return &value }

func TestGradeDecisionExpectationsPassesMatchingPersonaAndPresentation(t *testing.T) {
	decision := &relationship.Decision{
		Presentation: relationship.PresentationPlan{
			State: "waiting", Expression: "tense", Motion: "tense", VoiceStyle: "tense",
			VoiceSpeed: 1.0, HoldMS: 2400, ReturnMode: "decay_to_focus",
			Affect: relationship.AffectState{Valence: 0.1, Arousal: 0.6, Tension: 0.7, Confidence: 0.4, Engagement: 0.5},
		},
		Speech: &relationship.SpeechPlan{Content: relationship.ContentPolicy{
			Tone: "reserved", Stance: "reserve", HedgeLevel: "mild", MaxCharacters: 56, MaxSentences: 2, QuestionAllowed: false,
		}},
		AffectTransition: &relationship.AffectTransition{Trigger: "var_check", Source: "match"},
	}
	result := &StepResult{}
	gradeDecisionExpectations(result, decision, &AffectExpectation{
		MinTension: floatPointer(0.6), MaxConfidence: floatPointer(0.5), Tone: "reserved", Stance: "reserve",
		HedgeLevel: "mild", MaxCharacters: intPointer(56), MaxSentences: intPointer(2), QuestionAllowed: boolPointer(false),
		RequireTransition: true, TransitionTrigger: "var",
	}, &PresentationExpectation{
		State: "waiting", Expression: "tense", Motion: "tense", VoiceStyle: "tense",
		MinVoiceSpeed: floatPointer(0.9), MaxVoiceSpeed: floatPointer(1.1), HoldMS: intPointer(2400), ReturnMode: "decay_to_focus",
	})
	if len(result.Failures) != 0 {
		t.Fatalf("unexpected failures: %+v", result.Failures)
	}
}

func TestGradeDecisionExpectationsReportsMismatchesAndLegacyCompatibility(t *testing.T) {
	decision := &relationship.Decision{
		Presentation: relationship.PresentationPlan{State: "dialogue", Expression: "chat", Motion: "speak", VoiceStyle: "natural", VoiceSpeed: 1.0, HoldMS: 1800, ReturnMode: "decay_to_focus"},
		Speech:       &relationship.SpeechPlan{Content: relationship.ContentPolicy{Tone: "relaxed", Stance: "independent", HedgeLevel: "none"}},
	}
	result := &StepResult{}
	gradeDecisionExpectations(result, decision, &AffectExpectation{
		MinTension: floatPointer(0.9), Tone: "reserved", Stance: "reserve", RequireTransition: true,
	}, &PresentationExpectation{State: "waiting", Expression: "tense", Motion: "analysis", HoldMS: intPointer(2400)})
	if len(result.Failures) == 0 {
		t.Fatal("expected mismatch failures")
	}
	categories := map[string]bool{}
	for _, failure := range result.Failures {
		categories[failure.Category] = true
	}
	if !categories["character"] || !categories["presentation"] {
		t.Fatalf("failure categories = %+v", result.Failures)
	}

	legacy := &StepResult{}
	gradeDecisionExpectations(legacy, &relationship.Decision{}, nil, nil)
	if len(legacy.Failures) != 0 {
		t.Fatalf("legacy decision without expectations failed: %+v", legacy.Failures)
	}
	missing := &StepResult{}
	gradeDecisionExpectations(missing, nil, &AffectExpectation{}, nil)
	if len(missing.Failures) != 1 || missing.Failures[0].Category != "character" {
		t.Fatalf("missing decision failures = %+v", missing.Failures)
	}
}
