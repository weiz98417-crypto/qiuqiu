package matchstate

import (
	"context"
	"errors"
	"net/url"
	"os"
	"qiuqiu/internal/operatorwrite"
	"testing"
	"time"
)

func TestPostgresCompositionsIntegration(t *testing.T) {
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
	id := "composer-" + time.Now().Format("20060102150405.000000000")
	cmd := goalCommand("first")
	cmd.Composition.Actions = []FootballAction{{ID: "pass", Kind: "pass", TeamID: "home", Actors: []Actor{{Kind: "player", State: "known", Name: "亚马尔", TeamID: "home"}}}, {ID: "block", Kind: "block", TeamID: "away", Actors: []Actor{{Kind: "player", State: "known", Name: "诺伊尔", TeamID: "away"}}, TargetActionID: "pass", Relation: "targets"}}
	r, err := s.PublishComposition(ctx, id, cmd)
	if err != nil {
		t.Fatal(err)
	}
	if r.Snapshot.Score.Home != 1 {
		t.Fatalf("score %+v", r)
	}
	replay, err := s.PreviewComposition(ctx, id, cmd)
	if err != nil || !replay.Replayed {
		t.Fatalf("receipt %+v %v", replay, err)
	}
	var count int
	if err = s.pool.QueryRow(ctx, `SELECT count(*) FROM outbox_messages WHERE aggregate_id=$1`, outboxAggregateID(publicationEvent(r))).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("outboxes %d", count)
	}
	reopened, err := OpenPostgresStore(ctx, url, "../../migrations")
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	c, err := reopened.Composition(ctx, id, cmd.Composition.ID)
	if err != nil || len(c.Actions) != 2 || len(c.Actions[0].Actors) != 1 || c.Actions[1].TargetActionID != "pass" {
		t.Fatalf("reopen %+v %v", c, err)
	}
	if got := reopened.PublicSnapshot(id).Score.Home; got != 1 {
		t.Fatalf("reopen score %d", got)
	}
	update := CompositionCommand{CommandID: "bad", Mode: "publish", OperatorID: "director", ExpectedRevision: c.Revision, ExpectedMatchFactVersion: r.MatchFactVersion, Reason: "invalid relation", Composition: c}
	update.Composition.Actions[0].TargetActionID = "missing"
	update.Composition.Actions[0].Relation = "targets"
	if _, err = s.PublishComposition(ctx, id, update); !errors.Is(err, ErrInvalid) {
		t.Fatalf("bad batch: %v", err)
	}
	all, v, err := s.Compositions(ctx, id)
	if err != nil || len(all) != 1 || v != r.MatchFactVersion {
		t.Fatalf("partial mutation %+v %d %v", all, v, err)
	}
	// A process-only publication and a legacy fact must share a monotonic waterline.
	process := goalCommand("process")
	process.ExpectedMatchFactVersion = v
	process.Composition.Outcomes = nil
	process.Composition.Actions = cmd.Composition.Actions
	r, err = s.PublishComposition(ctx, id, process)
	if err != nil {
		t.Fatal(err)
	}
	e, _, err := s.Create(id, MatchEvent{Source: "operator", EventType: "operator_note", Period: "second_half", Clock: "63:00", Intensity: 3, Description: "后续备注", Score: Score{Home: 1}, Confirmed: true, FactStatus: FactStatusConfirmed, Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	if e.RecordedSequence <= r.MatchFactVersion {
		t.Fatalf("sequence %d <= %d", e.RecordedSequence, r.MatchFactVersion)
	}
}

func TestPostgresCompositionCalibrationRollbackAndSingleConnection(t *testing.T) {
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
	id := "calibration-one-connection-" + time.Now().Format("20060102150405.000000000")
	cmd := goalCommand("cal")
	cmd.Composition.Outcomes = []FormalOutcome{{ID: "cal", Kind: "score_calibration", Ruling: "valid", Review: "none", Verification: "confirmed", Source: "官方", Calibration: &Calibration{Before: Score{}, After: Score{Home: 1}, Reason: "接入中途比赛"}}}
	r, err := s.PublishComposition(ctx, id, cmd)
	if err != nil {
		t.Fatal(err)
	}
	calibrationID := r.Composition.Outcomes[0].FactID
	cmd = goalCommand("covered-goal")
	cmd.ExpectedMatchFactVersion = r.MatchFactVersion
	cmd.Composition.Outcomes[0].Goal.CalibrationFactID = calibrationID
	r, err = s.PublishComposition(ctx, id, cmd)
	if err != nil || r.Snapshot.Score.Home != 1 {
		t.Fatalf("covered goal: %+v %v", r, err)
	}
	cmd = CompositionCommand{CommandID: "cancel", Mode: "publish", OperatorID: "d", ExpectedRevision: r.Composition.Revision, ExpectedMatchFactVersion: r.MatchFactVersion, Reason: "VAR取消", Composition: r.Composition}
	cmd.Composition.Outcomes[0].Ruling = "invalid"
	r, err = s.PublishComposition(ctx, id, cmd)
	if err != nil || r.Snapshot.Score.Home != 0 {
		t.Fatalf("cancel: %+v %v", r, err)
	}
	// A read inside a caller-owned transaction must reuse its only connection,
	// see its clock stage, and roll back the whole publication on failure.
	writes, err := operatorwrite.OpenPostgresService(ctx, parsed.String())
	if err != nil {
		t.Fatal(err)
	}
	defer writes.Close()
	rollbackID := id + "-rollback"
	_, _, err = writes.Execute(ctx, operatorwrite.Request{MatchID: rollbackID, Key: "rollback", PayloadHash: "rollback", Operation: "compositions.publish", Atomic: true}, func(opCtx context.Context) (operatorwrite.Response, error) {
		clock, e := s.SetClockOperator(opCtx, rollbackID, ClockCommand{Action: "apply_stage", Period: "second_half", CommandID: "stage", OperatorID: "d"})
		if e != nil {
			return operatorwrite.Response{}, e
		}
		_, v, e := s.Compositions(opCtx, rollbackID)
		if e != nil {
			return operatorwrite.Response{}, e
		}
		c := goalCommand("rolled-goal")
		c.ExpectedMatchFactVersion = v
		if _, e = s.PublishComposition(opCtx, rollbackID, c); e != nil {
			return operatorwrite.Response{}, e
		}
		snapshot, e := s.PublicSnapshotOperator(opCtx, rollbackID)
		if e != nil {
			return operatorwrite.Response{}, e
		}
		if snapshot.MatchClock.Version != clock.Version || snapshot.Score.Home != 1 {
			return operatorwrite.Response{}, errors.New("snapshot did not see its own transaction")
		}
		return operatorwrite.Response{}, errors.New("simulate response persistence failure")
	})
	if err == nil {
		t.Fatal("expected rollback")
	}
	all, _, err := s.Compositions(ctx, rollbackID)
	if err != nil || len(all) != 0 {
		t.Fatalf("partial composition persisted: %+v %v", all, err)
	}
	snapshot, err := s.compositionSnapshot(ctx, id)
	if err != nil || snapshot.Score.Home != 0 {
		t.Fatalf("snapshot: %+v %v", snapshot, err)
	}
	reopened, err := OpenPostgresStore(ctx, parsed.String(), "../../migrations")
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	replay, err := reopened.PublishComposition(ctx, id, cmd)
	if err != nil || !replay.Replayed || replay.Snapshot.Score.Home != 0 {
		t.Fatalf("reopen replay: %+v %v", replay, err)
	}
}
