package matchstate

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestCompositionTypedResultsRejectIndependentLegacyMutations(t *testing.T) {
	for _, operation := range []string{"confirm", "revoke", "reconcile", "correct"} {
		t.Run(operation, func(t *testing.T) {
			s := NewStore()
			cmd := goalCommand("typed")
			if operation == "confirm" {
				cmd.Mode = "candidate"
			}
			r, err := s.PublishComposition(context.Background(), "typed-guard", cmd)
			if err != nil {
				t.Fatal(err)
			}
			factID := r.Composition.Outcomes[0].FactID
			before := s.Events("typed-guard")[0]
			switch operation {
			case "confirm":
				_, _, err = s.ConfirmFact("typed-guard", factID, "director")
			case "revoke":
				_, _, err = s.RevokeFact("typed-guard", factID, "director")
			case "reconcile":
				_, _, err = s.ReconcileFact("typed-guard", factID, "director")
			case "correct":
				_, _, err = s.Correct("typed-guard", before.ID, MatchEvent{Source: "operator", EventType: "operator_note", Period: "second_half", Clock: "62:00", Intensity: 3, Description: "绕过完整事件修订"})
			}
			if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "完整事件") {
				t.Fatalf("independent %s accepted or unclear error: %v", operation, err)
			}
			_, version, readErr := s.Compositions(context.Background(), "typed-guard")
			after := s.Events("typed-guard")[0]
			if readErr != nil || version != r.MatchFactVersion || after.FactRevision != before.FactRevision || after.FactStatus != before.FactStatus {
				t.Fatalf("rejected command mutated ledger: %+v version=%d err=%v", after, version, readErr)
			}
		})
	}
}

func TestCurrentCompositionUsesLedgerFactRevision(t *testing.T) {
	c := goalCommand("read").Composition
	c.Outcomes[0].FactID = "goal"
	c.Outcomes[0].FactRevision = 1
	outcome := cloneJSON(c.Outcomes[0])
	got := currentComposition(c, []MatchEvent{{FactID: "goal", FactRevision: 4, FactStatus: FactStatusConfirmed, Status: "active", FormalOutcome: &outcome}})
	if got.Outcomes[0].FactRevision != 4 {
		t.Fatalf("stale embedded revision: %+v", got.Outcomes[0])
	}
}

func TestLegacyFactMutationsAdvanceCompositionVersion(t *testing.T) {
	s := NewStore()
	ctx := context.Background()
	e, _, err := s.Create("legacy-version", MatchEvent{Source: "provider", Period: "first_half", Clock: "12:00", EventType: "shot", TeamID: "home", Description: "候选射门", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	cmd := goalCommand("process-only")
	cmd.ExpectedMatchFactVersion = e.RecordedSequence
	cmd.Composition.Outcomes = nil
	cmd.Composition.Actions = []FootballAction{{ID: "pass", Kind: "pass", TeamID: "home", Actors: []Actor{{Kind: "unknown", State: "unknown", TeamID: "home"}}, Result: ActionResult{Main: "pending"}}}
	r, err := s.PublishComposition(ctx, "legacy-version", cmd)
	if err != nil {
		t.Fatal(err)
	}
	confirmed, _, err := s.ConfirmFact("legacy-version", e.FactID, "director")
	if err != nil {
		t.Fatal(err)
	}
	_, confirmedVersion, err := s.Compositions(ctx, "legacy-version")
	if err != nil || confirmedVersion <= r.MatchFactVersion {
		t.Fatalf("confirm version %d <= composition version %d: %v", confirmedVersion, r.MatchFactVersion, err)
	}
	if confirmed.RecordedSequence != e.RecordedSequence {
		t.Fatal("confirmation changed original replay order")
	}
	stale := goalCommand("stale")
	stale.ExpectedMatchFactVersion = r.MatchFactVersion
	if _, err = s.PublishComposition(ctx, "legacy-version", stale); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale compose accepted: %v", err)
	}
	revoked, _, err := s.RevokeFact("legacy-version", e.FactID, "director")
	if err != nil {
		t.Fatal(err)
	}
	if revoked.RecordedSequence != e.RecordedSequence {
		t.Fatal("revocation changed original replay order")
	}
	_, version, err := s.Compositions(ctx, "legacy-version")
	if err != nil || version <= confirmedVersion {
		t.Fatalf("version %d <= confirmed %d: %v", version, confirmedVersion, err)
	}
}

func TestResetClearsCompositionVersionAndCommandReceipts(t *testing.T) {
	s := NewStore()
	ctx := context.Background()
	cmd := goalCommand("reset")
	if _, err := s.PublishComposition(ctx, "reset", cmd); err != nil {
		t.Fatal(err)
	}
	if err := s.Reset("reset"); err != nil {
		t.Fatal(err)
	}
	items, version, err := s.Compositions(ctx, "reset")
	if err != nil || len(items) != 0 || version != 0 {
		t.Fatalf("old state survived reset: %+v v=%d %v", items, version, err)
	}
	r, err := s.PublishComposition(ctx, "reset", cmd)
	if err != nil || r.Replayed {
		t.Fatalf("old receipt survived reset: %+v %v", r, err)
	}
}

func TestFactConflictMutationVersionPreservesRecordingOrder(t *testing.T) {
	input := FactLedgerProjectInput{MatchID: "conflict-version", MatchFactVersion: 20, Events: []MatchEvent{
		{ID: "accepted", FactID: "accepted", Status: "active", FactStatus: FactStatusConfirmed, Confirmed: true, FactRevision: 1, RecordedSequence: 1},
		{ID: "candidate", FactID: "candidate", Status: "active", FactStatus: FactStatusConflict, FactRevision: 1, RecordedSequence: 2},
	}}
	conflict := FactConflict{ID: "conflict", MatchID: input.MatchID, Status: ConflictStatusOpen, Members: []FactConflictMember{{FactID: "accepted", Role: ConflictMemberAccepted}, {FactID: "candidate", Role: ConflictMemberCandidate}}, Edges: []FactConflictEdge{{LeftFactID: "accepted", RightFactID: "candidate"}}}
	r, err := (FactLedgerEngine{}).ResolveConflict(input, conflict, []string{"candidate"}, "director", "采用候选")
	if err != nil || r.MatchFactVersion != 21 {
		t.Fatalf("conflict waterline: %+v %v", r, err)
	}
	for i, event := range r.Events {
		if event.RecordedSequence != input.Events[i].RecordedSequence {
			t.Fatal("conflict changed original replay order")
		}
	}
	outcome := goalCommand("typed").Composition.Outcomes[0]
	input.Events[0].FormalOutcome = &outcome
	if _, err = (FactLedgerEngine{}).ResolveConflict(input, conflict, []string{"candidate"}, "director", "不能单独撤销完整事件子项"); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "完整事件") {
		t.Fatalf("typed conflict escaped guard: %v", err)
	}
}
