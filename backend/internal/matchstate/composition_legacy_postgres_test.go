package matchstate

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func TestPostgresCompositionLegacyVersionSurvivesReopen(t *testing.T) {
	url := os.Getenv("DATABASE_URL")
	if url == "" {
		t.Skip("DATABASE_URL not set")
	}
	ctx := context.Background()
	s, err := OpenPostgresStore(ctx, url, "../../migrations")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	id := "legacy-version-" + time.Now().Format("20060102150405.000000000")
	defer s.Reset(id)
	e, _, err := s.Create(id, MatchEvent{Source: "provider", Period: "first_half", Clock: "12:00", EventType: "shot", TeamID: "home", Description: "候选射门", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	cmd := goalCommand("process")
	cmd.ExpectedMatchFactVersion = e.RecordedSequence
	cmd.Composition.Outcomes = nil
	cmd.Composition.Actions = []FootballAction{{ID: "pass", Kind: "pass", TeamID: "home", Actors: []Actor{{Kind: "unknown", State: "unknown", TeamID: "home"}}, Result: ActionResult{Main: "pending"}}}
	r, err := s.PublishComposition(ctx, id, cmd)
	if err != nil {
		t.Fatal(err)
	}
	confirmed, _, err := s.ConfirmFact(id, e.FactID, "director")
	if err != nil {
		t.Fatal(err)
	}
	if confirmed.RecordedSequence != e.RecordedSequence {
		t.Fatal("original recording order changed")
	}
	reopened, err := OpenPostgresStore(ctx, url, "../../migrations")
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	_, version, err := reopened.Compositions(ctx, id)
	if err != nil || version <= r.MatchFactVersion {
		t.Fatalf("version not persisted: %d <= %d: %v", version, r.MatchFactVersion, err)
	}
	stale := goalCommand("stale")
	stale.ExpectedMatchFactVersion = r.MatchFactVersion
	if _, err = reopened.PublishComposition(ctx, id, stale); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale command accepted after reopen: %v", err)
	}
	if _, _, err = reopened.RevokeFact(id, e.FactID, "director"); err != nil {
		t.Fatal(err)
	}
	_, revokedVersion, err := s.Compositions(ctx, id)
	if err != nil || revokedVersion <= version {
		t.Fatalf("revocation version not shared: %d <= %d: %v", revokedVersion, version, err)
	}
	created, _, err := s.Create(id, MatchEvent{Source: "operator", EventType: "operator_note", Period: "second_half", Clock: "63:00", Intensity: 3, Description: "后续备注", Confirmed: true, Visibility: "public"})
	if err != nil || created.RecordedSequence <= revokedVersion {
		t.Fatalf("append ignored mutation waterline: %d <= %d: %v", created.RecordedSequence, revokedVersion, err)
	}
	typed := goalCommand("typed")
	typed.ExpectedMatchFactVersion = created.RecordedSequence
	typedResult, err := s.PublishComposition(ctx, id, typed)
	if err != nil {
		t.Fatal(err)
	}
	for _, operation := range []string{"revoke", "reconcile", "correct"} {
		factID := typedResult.Composition.Outcomes[0].FactID
		switch operation {
		case "revoke":
			_, _, err = reopened.RevokeFact(id, factID, "director")
		case "reconcile":
			_, _, err = reopened.ReconcileFact(id, factID, "director")
		case "correct":
			var original MatchEvent
			for _, event := range reopened.Events(id) {
				if event.FactID == factID && event.Status == "active" {
					original = event
				}
			}
			_, _, err = reopened.Correct(id, original.ID, MatchEvent{Source: "operator", EventType: "operator_note", Period: "second_half", Clock: "62:00", Intensity: 3, Description: "绕过父事件"})
		}
		if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "完整事件") {
			t.Fatalf("typed %s escaped guard: %v", operation, err)
		}
	}
	_, unchanged, err := reopened.Compositions(ctx, id)
	if err != nil || unchanged != typedResult.MatchFactVersion {
		t.Fatalf("failed guard changed version: %d != %d: %v", unchanged, typedResult.MatchFactVersion, err)
	}
	candidate := goalCommand("candidate")
	candidate.Mode = "candidate"
	candidate.ExpectedMatchFactVersion = unchanged
	candidateResult, err := s.PublishComposition(ctx, id, candidate)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = reopened.ConfirmFact(id, candidateResult.Composition.Outcomes[0].FactID, "director")
	if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "完整事件") {
		t.Fatalf("typed confirm escaped guard: %v", err)
	}
}
