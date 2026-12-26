package matchstate

import (
	"context"
	"errors"
	"testing"
)

func shootoutIdentityCommand(id, attemptID, opportunityID, team string, kickNumber int) CompositionCommand {
	cmd := goalCommand(id)
	cmd.Composition.Period = "shootout"
	cmd.Composition.Outcomes = nil
	other := "away"
	if team == "away" {
		other = "home"
	}
	cmd.Composition.ShootoutKicks = []ShootoutKick{{ID: attemptID, OpportunityID: opportunityID, TeamID: team, KickNumber: kickNumber, AttemptNumber: 1, Kicker: Actor{Kind: "unknown", State: "unknown", TeamID: team}, Goalkeeper: Actor{Kind: "unknown", State: "unknown", TeamID: other}, Result: "scored", Ruling: "valid"}}
	return cmd
}

func TestCompositionShootoutIdentitiesCannotBeReusedAcrossEvents(t *testing.T) {
	for _, tc := range []struct {
		name, attempt, opportunity, team string
		kick                             int
	}{
		{"same kick number different opportunity", "attempt2", "chance2", "home", 1},
		{"same attempt different event", "attempt1", "chance2", "home", 2},
		{"opportunity belongs to both teams", "attempt2", "chance1", "away", 1},
		{"same opportunity different kick number", "attempt2", "chance1", "home", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := NewStore()
			ctx := context.Background()
			r, err := s.PublishComposition(ctx, "shootout-identities", shootoutIdentityCommand("first", "attempt1", "chance1", "home", 1))
			if err != nil {
				t.Fatal(err)
			}
			next := shootoutIdentityCommand("second", tc.attempt, tc.opportunity, tc.team, tc.kick)
			next.ExpectedMatchFactVersion = r.MatchFactVersion
			if _, err = s.PublishComposition(ctx, "shootout-identities", next); !errors.Is(err, ErrInvalid) {
				t.Fatalf("identity collision accepted: %v", err)
			}
			if got := s.PublicSnapshot("shootout-identities").ShootoutScore; got != (Score{Home: 1}) {
				t.Fatalf("partial score mutation: %+v", got)
			}
		})
	}
}

func TestCompositionShootoutRetakeRequiresPublishedInvalidPreviousAttempt(t *testing.T) {
	s := NewStore()
	ctx := context.Background()
	first := shootoutIdentityCommand("candidate-first", "attempt1", "chance1", "home", 1)
	first.Mode = "candidate"
	first.Composition.ShootoutKicks[0].Ruling = "invalid"
	r, err := s.PublishComposition(ctx, "shootout-candidate-retake", first)
	if err != nil {
		t.Fatal(err)
	}
	retake := shootoutIdentityCommand("published-retake", "attempt2", "chance1", "home", 1)
	retake.ExpectedMatchFactVersion = r.MatchFactVersion
	retake.Composition.ShootoutKicks[0].AttemptNumber = 2
	retake.Composition.ShootoutKicks[0].PreviousAttemptID = "attempt1"
	if _, err = s.PublishComposition(ctx, "shootout-candidate-retake", retake); !errors.Is(err, ErrInvalid) {
		t.Fatalf("retake accepted without formally invalidated previous attempt: %v", err)
	}
	if got := s.PublicSnapshot("shootout-candidate-retake").ShootoutScore; got != (Score{}) {
		t.Fatalf("rejected retake changed shootout score: %+v", got)
	}
}
