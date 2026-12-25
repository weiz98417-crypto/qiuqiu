package matchstate

import (
	"context"
	"errors"
	"net/url"
	"os"
	"testing"
	"time"

	"qiuqiu/internal/operatorwrite"
)

func TestPostgresContextEventsUseCallerTransaction(t *testing.T) {
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		t.Skip("DATABASE_URL not set")
	}
	parsed, err := url.Parse(databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	query := parsed.Query()
	query.Set("pool_max_conns", "1")
	parsed.RawQuery = query.Encode()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	s, err := OpenPostgresStore(ctx, parsed.String(), "../../migrations")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	id := "context-transaction-" + time.Now().Format("20060102150405.000000000")
	defer s.Reset(id)
	first, err := s.PublishComposition(ctx, id, goalCommand("goal"))
	if err != nil {
		t.Fatal(err)
	}
	factID := first.Composition.Outcomes[0].FactID
	check := func(events []MatchEvent, revision int, ruling string, score int) error {
		if len(events) != 1 || events[0].Publication == nil {
			return errors.New("context must contain one parent without duplicate child facts")
		}
		c := events[0].Publication.Composition
		if c.Revision != revision || len(c.Outcomes) != 1 || c.Outcomes[0].FactID != factID || c.Outcomes[0].Ruling != ruling || events[0].Score.Home != score {
			return errors.New("context mixed process revision and authoritative child facts")
		}
		return nil
	}
	writes, err := operatorwrite.OpenPostgresService(ctx, parsed.String())
	if err != nil {
		t.Fatal(err)
	}
	defer writes.Close()
	rollback := errors.New("simulate response persistence failure")
	readOwnCorrection := false
	_, _, err = writes.Execute(ctx, operatorwrite.Request{MatchID: id, Key: "cancel", PayloadHash: "cancel", Operation: "compositions.publish", Atomic: true}, func(opCtx context.Context) (operatorwrite.Response, error) {
		cmd := CompositionCommand{CommandID: "cancel", Mode: "publish", OperatorID: "director", ExpectedRevision: first.Composition.Revision, ExpectedMatchFactVersion: first.MatchFactVersion, Reason: "VAR取消", Composition: first.Composition}
		cmd.Composition.Outcomes[0].Ruling = "invalid"
		cmd.Composition.Outcomes[0].Review = "complete"
		if _, err := s.PublishComposition(opCtx, id, cmd); err != nil {
			return operatorwrite.Response{}, err
		}
		// Reusing the transaction sees the unpublished correction and avoids
		// waiting on the match lock already owned by this same operation.
		events, err := s.ContextEvents(opCtx, id)
		if err != nil {
			return operatorwrite.Response{}, err
		}
		if err := check(events, 2, "invalid", 0); err != nil {
			return operatorwrite.Response{}, err
		}
		readOwnCorrection = true
		return operatorwrite.Response{}, rollback
	})
	if !errors.Is(err, rollback) || !readOwnCorrection {
		t.Fatalf("context did not read its own correction before rollback: %v", err)
	}
	events, err := s.ContextEvents(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if err := check(events, 1, "valid", 1); err != nil {
		t.Fatalf("rolled-back correction leaked: %+v: %v", events, err)
	}
}
