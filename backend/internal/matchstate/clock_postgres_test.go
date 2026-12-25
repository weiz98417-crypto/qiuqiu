package matchstate

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"qiuqiu/internal/operatorwrite"
)

func TestPostgresClockStageAtomicHistoryReplayAndReopen(t *testing.T) {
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
	service, err := operatorwrite.OpenPostgresService(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	id := "clock-atomic-" + time.Now().Format("20060102150405.000000000")
	defer s.Reset(id)
	cmd := ClockCommand{Action: "apply_stage", Period: "second_half", CommandID: "second-half", OperatorID: "director", Reason: "裁判鸣哨", Reference: "比赛画面"}
	req := operatorwrite.Request{MatchID: id, Key: "phase", PayloadHash: "phase", Operation: "match.clock", Atomic: true}
	_, _, err = service.Execute(ctx, req, func(operationCtx context.Context) (operatorwrite.Response, error) {
		if _, e := s.SetClockOperator(operationCtx, id, cmd); e != nil {
			return operatorwrite.Response{}, e
		}
		return operatorwrite.Response{}, errors.New("simulate response persistence failure")
	})
	if err == nil {
		t.Fatal("expected rollback")
	}
	if clock := s.Clock(id); clock.Version != 0 {
		t.Fatalf("rolled-back clock %+v", clock)
	}
	if events := s.PublicEvents(id); len(events) != 0 {
		t.Fatalf("rolled-back facts %+v", events)
	}
	history, err := s.ClockHistory(ctx, id)
	if err != nil || len(history) != 0 {
		t.Fatalf("rolled-back history %+v %v", history, err)
	}
	var count int
	if err = s.pool.QueryRow(ctx, `SELECT count(*) FROM outbox_messages WHERE payload->>'matchId'=$1`, id).Scan(&count); err != nil || count != 0 {
		t.Fatalf("rolled-back notifications %d %v", count, err)
	}
	_, _, err = service.Execute(ctx, req, func(operationCtx context.Context) (operatorwrite.Response, error) {
		clock, e := s.SetClockOperator(operationCtx, id, cmd)
		if e != nil {
			return operatorwrite.Response{}, e
		}
		inside, e := s.ClockOperator(operationCtx, id)
		if e != nil || inside.Period != clock.Period || inside.Version != clock.Version {
			return operatorwrite.Response{}, errors.New("clock transaction read did not see its own stage")
		}
		return operatorwrite.JSONResponse(200, clock)
	})
	if err != nil {
		t.Fatal(err)
	}
	clock := s.Clock(id)
	if !clock.Running || clock.ElapsedSeconds != 2700 || clock.LastOperation.Reference != "比赛画面" {
		t.Fatalf("committed clock %+v", clock)
	}
	events := s.PublicEvents(id)
	if len(events) != 1 || events[0].FormalOutcome == nil || events[0].FormalOutcome.Detail != "second_half" || clock.LastOperation.FactID != events[0].FactID {
		t.Fatalf("phase fact %+v clock %+v", events, clock)
	}
	reopened, err := OpenPostgresStore(ctx, url, "../../migrations")
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	replay, err := reopened.SetClock(id, cmd)
	if err != nil || replay.Version != clock.Version {
		t.Fatalf("reopen replay %+v %v", replay, err)
	}
	history, err = reopened.ClockHistory(ctx, id)
	if err != nil || len(history) != 1 || history[0].OperatorID != "director" {
		t.Fatalf("history %+v %v", history, err)
	}
	if err = s.pool.QueryRow(ctx, `SELECT count(*) FROM outbox_messages WHERE payload->>'matchId'=$1`, id).Scan(&count); err != nil || count != 2 {
		t.Fatalf("atomic fact+clock notifications %d %v", count, err)
	}
}

func TestPostgresClockNotificationsWaitForCommitAndNeverMoveBackwards(t *testing.T) {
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
	service, err := operatorwrite.OpenPostgresService(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	id := "clock-notification-" + time.Now().Format("20060102150405.000000000")
	defer s.Reset(id)
	updates, unsubscribe := s.SubscribeClock(id)
	defer unsubscribe()
	request := operatorwrite.Request{MatchID: id, Key: "start", PayloadHash: "start", Operation: "match.clock", Atomic: true}
	_, _, err = service.Execute(ctx, request, func(operationCtx context.Context) (operatorwrite.Response, error) {
		clock, e := s.SetClockOperator(operationCtx, id, ClockCommand{Action: "start", CommandID: "start", OperatorID: "d"})
		if e != nil {
			return operatorwrite.Response{}, e
		}
		select {
		case <-updates:
			return operatorwrite.Response{}, errors.New("broadcast before operator commit")
		default:
		}
		return operatorwrite.JSONResponse(200, clock)
	})
	if err != nil {
		t.Fatal(err)
	}
	var outboxID int64
	var payload []byte
	if err = s.pool.QueryRow(ctx, `SELECT id,payload FROM outbox_messages WHERE aggregate_type='match_clock' AND payload->>'matchId'=$1`, id).Scan(&outboxID, &payload); err != nil {
		t.Fatal(err)
	}
	latest, err := s.SetClock(id, ClockCommand{Action: "pause", CommandID: "pause", ExpectedVersion: 1, OperatorID: "d"})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-updates:
	default:
	}
	if err = s.publishClockOutbox(ctx, outboxID, payload); err != nil {
		t.Fatal(err)
	}
	select {
	case update := <-updates:
		if update.Version != latest.Version || update.Running {
			t.Fatalf("stale notification %+v, want latest %+v", update, latest)
		}
	default:
		t.Fatal("committed notification missing")
	}
	if err = s.pool.QueryRow(ctx, `SELECT count(*) FROM outbox_messages WHERE id=$1 AND status='published'`, outboxID).Scan(&outboxID); err != nil || outboxID != 1 {
		t.Fatalf("notification receipt %d %v", outboxID, err)
	}
}
