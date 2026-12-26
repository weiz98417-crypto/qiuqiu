package matchstate

import (
	"context"
	"errors"
	"testing"
)

func TestCompositionStripsPayloadsFromPreviousOutcomeType(t *testing.T) {
	cmd := goalCommand("changed-type")
	o := &cmd.Composition.Outcomes[0]
	o.Kind = "foul"
	o.Goal.Scorer = Actor{Kind: "player", State: "known", TeamID: "home", Name: "旧射手"}
	o.Calibration = &Calibration{After: Score{Home: 9}}
	o.Substitution = &Substitution{}
	o.TacticalState = &TacticalState{}
	o.ShootoutKick = &ShootoutKick{}
	s := NewStore()
	r, err := s.PublishComposition(context.Background(), "shape", cmd)
	if err != nil {
		t.Fatal(err)
	}
	got := r.Composition.Outcomes[0]
	if got.Goal != nil || got.Calibration != nil || got.Substitution != nil || got.TacticalState != nil || got.ShootoutKick != nil {
		t.Fatalf("stale payload persisted: %+v", got)
	}
	if r.Snapshot.Score != (Score{}) || len(s.Events("shape")[0].Participants) != 0 {
		t.Fatalf("stale payload polluted score/participants: %+v", r)
	}
	if cmd.Composition.Outcomes[0].Goal == nil {
		t.Fatal("normalization mutated caller draft")
	}
}

func TestCompositionSinglePlayerRolesRejectAbsentAndCollectiveActors(t *testing.T) {
	for _, role := range []string{"scorer", "kicker", "goalkeeper", "off", "on"} {
		for _, actor := range []Actor{{Kind: "player", State: "none"}, {Kind: "player", State: "not_applicable"}, {Kind: "team", State: "known"}, {Kind: "players", State: "known", Name: "多人"}, {Kind: "team", State: "unknown"}} {
			t.Run(role+"/"+actor.Kind+"/"+actor.State, func(t *testing.T) {
				cmd := goalCommand("single")
				switch role {
				case "scorer":
					cmd.Composition.Outcomes[0].Goal.Scorer = actor
				case "kicker", "goalkeeper":
					cmd = shootoutIdentityCommand("single", "a", "o", "home", 1)
					if role == "kicker" {
						cmd.Composition.ShootoutKicks[0].Kicker = actor
					} else {
						cmd.Composition.ShootoutKicks[0].Goalkeeper = actor
					}
				case "off", "on":
					cmd.Composition.Outcomes = nil
					unknown := Actor{Kind: "unknown", State: "unknown", TeamID: "home"}
					cmd.Composition.Substitutions = []Substitution{{ID: "sub", TeamID: "home", Off: unknown, On: unknown}}
					if role == "off" {
						cmd.Composition.Substitutions[0].Off = actor
					} else {
						cmd.Composition.Substitutions[0].On = actor
					}
				}
				if _, err := (NewStore()).PublishComposition(context.Background(), "single", cmd); !errors.Is(err, ErrInvalid) {
					t.Fatalf("invalid single-player %s accepted: %+v %v", role, actor, err)
				}
			})
		}
	}
}

func TestCompositionShootoutRequiresShootoutPeriod(t *testing.T) {
	cmd := shootoutIdentityCommand("period", "a", "o", "home", 1)
	cmd.Composition.Period = "first_half"
	if _, err := (NewStore()).PublishComposition(context.Background(), "period", cmd); !errors.Is(err, ErrInvalid) {
		t.Fatalf("first-half shootout accepted: %v", err)
	}
}

func TestCompositionSpecialOutcomesRequireMatchingPayloadIdentity(t *testing.T) {
	unknownHome := Actor{Kind: "unknown", State: "unknown", TeamID: "home"}
	unknownAway := Actor{Kind: "unknown", State: "unknown", TeamID: "away"}
	for _, kind := range []string{"substitution", "tactical_state", "shootout_kick"} {
		t.Run(kind+"/missing", func(t *testing.T) {
			cmd := goalCommand("missing")
			cmd.Composition.Period = "shootout"
			o := &cmd.Composition.Outcomes[0]
			o.Kind = kind
			o.Goal = nil
			if _, err := (NewStore()).PublishComposition(context.Background(), "missing", cmd); !errors.Is(err, ErrInvalid) {
				t.Fatalf("missing payload accepted: %v", err)
			}
		})
		for _, mismatch := range []string{"team", "id"} {
			t.Run(kind+"/"+mismatch, func(t *testing.T) {
				cmd := goalCommand("identity")
				cmd.Composition.Period = "shootout"
				o := &cmd.Composition.Outcomes[0]
				o.Kind = kind
				o.Goal = nil
				id, team := "result", "home"
				if mismatch == "team" {
					team = "away"
				} else {
					id = "different"
				}
				switch kind {
				case "substitution":
					o.Substitution = &Substitution{ID: id, TeamID: team, Off: Actor{Kind: "unknown", State: "unknown", TeamID: team}, On: Actor{Kind: "unknown", State: "unknown", TeamID: team}}
				case "tactical_state":
					o.TacticalState = &TacticalState{ID: id, TeamID: team, Kind: "formation", Content: "4-4-2", StartClock: "62:00"}
				case "shootout_kick":
					kicker, keeper := unknownHome, unknownAway
					if team == "away" {
						kicker, keeper = unknownAway, unknownHome
					}
					o.ShootoutKick = &ShootoutKick{ID: id, TeamID: team, OpportunityID: "chance", KickNumber: 1, AttemptNumber: 1, Kicker: kicker, Goalkeeper: keeper, Result: "scored", Ruling: "valid"}
				}
				if _, err := (NewStore()).PublishComposition(context.Background(), "identity", cmd); !errors.Is(err, ErrInvalid) {
					t.Fatalf("outer/nested %s mismatch accepted: %v", mismatch, err)
				}
			})
		}
	}
	cmd := goalCommand("ruling")
	cmd.Composition.Period = "shootout"
	o := &cmd.Composition.Outcomes[0]
	o.Kind = "shootout_kick"
	o.Goal = nil
	o.ShootoutKick = &ShootoutKick{ID: o.ID, TeamID: o.TeamID, OpportunityID: "chance", KickNumber: 1, AttemptNumber: 1, Kicker: unknownHome, Goalkeeper: unknownAway, Result: "scored", Ruling: "invalid"}
	if _, err := (NewStore()).PublishComposition(context.Background(), "ruling", cmd); !errors.Is(err, ErrInvalid) {
		t.Fatalf("outer/nested ruling mismatch accepted: %v", err)
	}
}
