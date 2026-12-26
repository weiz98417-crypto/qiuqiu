package matchstate

import (
	"context"
	"errors"
	"testing"
)

func actionResultCommand(kind, main, destination, possession string) CompositionCommand {
	return CompositionCommand{
		CommandID: "action-result", OperatorID: "director", Mode: "publish",
		Composition: Composition{
			ID: "attack", Period: "second_half", Clock: "62:00",
			Response: CompositionResponse{Mode: "facts_only", Intensity: 3},
			Actions: []FootballAction{{
				ID: "a1", Kind: kind, TeamID: "home",
				Actors: []Actor{{Kind: "unknown", State: "unknown", TeamID: "home"}},
				Result: ActionResult{Main: main, BallDestination: destination, Possession: possession},
			}},
		},
	}
}

func TestCompositionActionResultRejectsInNetAndOutOfBounds(t *testing.T) {
	s := NewStore()
	cmd := actionResultCommand("shoot", "in_net", "touchline", "unknown")
	if _, err := s.PreviewComposition(context.Background(), "m", cmd); !errors.Is(err, ErrInvalid) {
		t.Fatalf("contradictory shot passed preview: %v", err)
	}
	if _, err := s.PublishComposition(context.Background(), "m", cmd); !errors.Is(err, ErrInvalid) {
		t.Fatalf("contradictory shot was published: %v", err)
	}
	all, version, err := s.Compositions(context.Background(), "m")
	if err != nil || len(all) != 0 || version != 0 {
		t.Fatalf("invalid action changed match state: %+v, %d, %v", all, version, err)
	}
}

func TestCompositionActionResultRejectsUnknownDimensions(t *testing.T) {
	for _, input := range []struct {
		name, destination, possession string
	}{
		{"destination", "stands", "unknown"},
		{"possession", "unknown", "goalkeeper"},
	} {
		t.Run(input.name, func(t *testing.T) {
			s := NewStore()
			cmd := actionResultCommand("pass", "completed", input.destination, input.possession)
			if _, err := s.PreviewComposition(context.Background(), "m", cmd); !errors.Is(err, ErrInvalid) {
				t.Fatalf("unsupported action dimension passed preview: %v", err)
			}
			if _, err := s.PublishComposition(context.Background(), "m", cmd); !errors.Is(err, ErrInvalid) {
				t.Fatalf("unsupported action dimension was published: %v", err)
			}
		})
	}
}

func TestCompositionActionResultRejectsContradictoryObservedResults(t *testing.T) {
	for _, input := range []struct {
		kind, main, destination string
	}{
		{"save", "抱住", "goal_line"},
		{"shoot", "被门将抱住", "touchline"},
		{"save", "抱住", "net"},
		{"shoot", "missed", "net"},
		{"shoot", "未中目标", "net"},
		{"shoot", "中门框未入", "net"},
		{"save", "触球但未阻止入网", "in_play"},
	} {
		t.Run(input.main+"_"+input.destination, func(t *testing.T) {
			s := NewStore()
			cmd := actionResultCommand(input.kind, input.main, input.destination, "unknown")
			if _, err := s.PreviewComposition(context.Background(), "m", cmd); !errors.Is(err, ErrInvalid) {
				t.Fatalf("contradictory observation passed preview: %v", err)
			}
			if _, err := s.PublishComposition(context.Background(), "m", cmd); !errors.Is(err, ErrInvalid) {
				t.Fatalf("contradictory observation was published: %v", err)
			}
		})
	}
}

func TestCompositionActionResultPreservesUncertainAndLegalObservations(t *testing.T) {
	for _, input := range []struct {
		kind, main, destination, possession string
	}{
		{"shoot", "in_net", "unknown", "unknown"},
		{"shoot", "in_net", "", ""},
		{"save", "挡出", "goal_line", "not_applicable"},
		{"save", "挡出", "touchline", "away"},
		{"save", "挡出", "in_play", "contested"},
		{"save", "抱住", "in_play", "home"},
		{"shoot", "saved", "unknown", "unknown"},
		{"shoot", "blocked", "unknown", "unknown"},
		{"pass", "双方仍在争夺，结果未确认", "unknown", "contested"},
		{"press", "pending", "not_applicable", "not_applicable"},
	} {
		t.Run(input.main+"_"+input.destination, func(t *testing.T) {
			s := NewStore()
			cmd := actionResultCommand(input.kind, input.main, input.destination, input.possession)
			preview, err := s.PreviewComposition(context.Background(), "m", cmd)
			if err != nil {
				t.Fatalf("legal or uncertain observation rejected in preview: %v", err)
			}
			published, err := s.PublishComposition(context.Background(), "m", cmd)
			if err != nil {
				t.Fatalf("legal or uncertain observation rejected on publication: %v", err)
			}
			for _, result := range []CompositionResult{preview, published} {
				if got := result.Composition.Actions[0].Result; got != cmd.Composition.Actions[0].Result {
					t.Fatalf("observation was silently overwritten: %+v", got)
				}
				if result.Snapshot.Score.Home != 0 || result.Snapshot.Score.Away != 0 {
					t.Fatalf("action observation changed the official score: %+v", result.Snapshot.Score)
				}
			}
		})
	}
}
