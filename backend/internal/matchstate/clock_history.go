package matchstate

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"qiuqiu/internal/operatorwrite"
)

// ClockHistoryRepository exposes attributed clock operations separately from
// formal match facts. Pausing the operator clock never invents an interruption.
type ClockHistoryRepository interface {
	ClockHistory(context.Context, string) ([]ClockOperation, error)
}

type OperatorClockRepository interface {
	SetClockOperator(context.Context, string, ClockCommand) (MatchClock, error)
}

func (s *PostgresStore) ClockOperator(ctx context.Context, matchID string) (MatchClock, error) {
	queryer := interface {
		QueryRow(context.Context, string, ...any) pgx.Row
	}(s.pool)
	if tx, ok := operatorwrite.Transaction(ctx); ok {
		queryer = tx
	}
	return readMatchClock(ctx, queryer, matchID)
}

func readMatchClock(ctx context.Context, queryer interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, matchID string) (MatchClock, error) {
	clock := defaultMatchClock(matchID)
	var metadata []byte
	err := queryer.QueryRow(ctx, `SELECT period,elapsed_seconds,running,anchor_at,source,version,updated_at,metadata FROM match_clocks WHERE match_id=$1`, strings.TrimSpace(matchID)).Scan(&clock.Period, &clock.ElapsedSeconds, &clock.Running, &clock.AnchorAt, &clock.Source, &clock.Version, &clock.UpdatedAt, &metadata)
	if err == pgx.ErrNoRows {
		return clock, nil
	}
	if err != nil {
		return MatchClock{}, err
	}
	if err = json.Unmarshal(metadata, &clock); err != nil {
		return MatchClock{}, err
	}
	return normalizeMatchClock(matchID, clock), nil
}

func (s *Store) SetClockOperator(_ context.Context, matchID string, command ClockCommand) (MatchClock, error) {
	return s.SetClock(matchID, command)
}

func (s *Store) ClockHistory(_ context.Context, matchID string) ([]ClockOperation, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	history := s.clockHistory[strings.TrimSpace(matchID)]
	result := make([]ClockOperation, 0, len(history))
	for i := len(history) - 1; i >= 0 && len(result) < 100; i-- {
		result = append(result, cloneJSON(history[i]))
	}
	return result, nil
}

func (s *PostgresStore) ClockHistory(ctx context.Context, matchID string) ([]ClockOperation, error) {
	rows, err := s.pool.Query(ctx, `SELECT result FROM match_clock_operations WHERE match_id=$1 ORDER BY version DESC LIMIT 100`, strings.TrimSpace(matchID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]ClockOperation, 0)
	for rows.Next() {
		var data []byte
		var clock MatchClock
		if err := rows.Scan(&data); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(data, &clock); err != nil {
			return nil, err
		}
		if clock.LastOperation != nil {
			result = append(result, *clock.LastOperation)
		}
	}
	return result, rows.Err()
}

// Clock notifications are committed alongside the command, so an outer
// operator transaction cannot broadcast state which later rolls back.
func (s *PostgresStore) publishClockOutbox(ctx context.Context, id int64, payload []byte) error {
	var clock MatchClock
	if err := json.Unmarshal(payload, &clock); err != nil {
		return err
	}
	// A delayed notification carries the latest authoritative value, never a
	// stale anchor from before a newer adjustment or phase transition.
	s.publishClock(s.Clock(clock.MatchID))
	_, err := s.pool.Exec(ctx, `UPDATE outbox_messages SET status='published',published_at=now(),last_error='',updated_at=now() WHERE id=$1`, id)
	return err
}

func phaseClockFact(current MatchClock, next *MatchClock, command ClockCommand, now time.Time) *MatchEvent {
	action := strings.ToLower(strings.TrimSpace(command.Action))
	if action != "apply_stage" && (action != "start" && action != "continue" || current.Period == next.Period) {
		return nil
	}
	if next.LastOperation == nil {
		return nil
	}
	id := newEventID()
	next.LastOperation.FactID = id
	description := clockStageDescription(next.Period)
	stamp := now.UTC().Format(time.RFC3339Nano)
	return &MatchEvent{ID: id, MatchID: next.MatchID, FactID: id, FactRevision: 1, FactStatus: FactStatusConfirmed, Status: "active", Visibility: "public", Confirmed: true, ConfirmedBy: command.OperatorID, Source: next.Source, OperatorID: command.OperatorID, Period: next.Period, Clock: fmt.Sprintf("%02d:%02d", next.ElapsedSeconds/60, next.ElapsedSeconds%60), EventType: "phase", Description: description, Intensity: 1, Confidence: 1, Tags: []string{"proactive=quiet"}, FormalOutcome: &FormalOutcome{ID: id, FactID: id, FactRevision: 1, Kind: "phase", Ruling: "valid", Review: "none", Verification: "confirmed", Source: next.Source, Description: description, Detail: next.Period}, CreatedAt: stamp, UpdatedAt: stamp, PublicAt: stamp}
}

func clockStageDescription(period string) string {
	switch period {
	case "pre_match":
		return "进入赛前"
	case "first_half":
		return "上半场开始"
	case "halftime":
		return "进入中场休息"
	case "second_half":
		return "下半场开始"
	case "pre_extra_time":
		return "进入加时前休息"
	case "extra_time", "extra_time_first_half":
		return "加时上半场开始"
	case "extra_time_halftime":
		return "进入加时中场休息"
	case "extra_time_second_half":
		return "加时下半场开始"
	case "pre_shootout":
		return "进入点球大战准备"
	case "shootout":
		return "点球大战开始"
	case "fulltime":
		return "比赛结束"
	default:
		return "比赛阶段变更"
	}
}
