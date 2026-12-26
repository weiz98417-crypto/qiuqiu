package matchstate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

type FactOutboxRecoveryStatus struct {
	Pending   int `json:"pending"`
	Failed    int `json:"failed"`
	Retryable int `json:"retryable"`
}

type FactOutboxRecoveryResult struct {
	Requeued int `json:"requeued"`
	Blocked  int `json:"blocked"`
}

func (store *PostgresStore) FactOutboxRecoveryStatus(ctx context.Context, matchID string) (FactOutboxRecoveryStatus, error) {
	status := FactOutboxRecoveryStatus{}
	err := store.pool.QueryRow(ctx, `SELECT
		count(*) FILTER (WHERE o.status='pending'),
		count(*) FILTER (WHERE o.status='failed'),
		count(*) FILTER (WHERE e.id IS NOT NULL AND e.status='active' AND e.fact_status IN ('confirmed','reconciled','revoked')
			AND o.payload->>'factStatus'=e.fact_status AND o.payload->>'factRevision'=e.fact_revision::text)
		FROM outbox_messages o LEFT JOIN match_events e ON e.id=o.payload->>'id' AND e.match_id=$1
		WHERE o.aggregate_type='match_event' AND o.status IN ('pending','failed') AND o.payload->>'matchId'=$1`, matchID).Scan(&status.Pending, &status.Failed, &status.Retryable)
	return status, err
}

func (store *PostgresStore) RecoverFactOutbox(ctx context.Context, matchID string, limit int) (FactOutboxRecoveryResult, error) {
	result := FactOutboxRecoveryResult{}
	if strings.TrimSpace(matchID) == "" {
		return result, ErrInvalid
	}
	if limit < 1 || limit > 100 {
		limit = 20
	}
	transaction, owned, err := store.beginMutation(ctx)
	if err != nil {
		return result, err
	}
	defer rollbackOwnedMutation(ctx, transaction, owned)
	if err := lockMatchMutation(ctx, transaction, matchID); err != nil {
		return result, err
	}
	if err := transaction.QueryRow(ctx, `SELECT count(*)
		FROM outbox_messages o LEFT JOIN match_events e ON e.id=o.payload->>'id' AND e.match_id=$1
		WHERE o.aggregate_type='match_event' AND o.status IN ('pending','failed') AND o.payload->>'matchId'=$1
		AND NOT COALESCE(e.id IS NOT NULL AND e.status='active' AND e.fact_status IN ('confirmed','reconciled','revoked')
			AND o.payload->>'factStatus'=e.fact_status AND o.payload->>'factRevision'=e.fact_revision::text,false)
	`, matchID).Scan(&result.Blocked); err != nil {
		return result, err
	}
	rows, err := transaction.Query(ctx, `SELECT o.id
		FROM outbox_messages o JOIN match_events e ON e.id=o.payload->>'id' AND e.match_id=$1
		WHERE o.aggregate_type='match_event' AND o.status IN ('pending','failed') AND o.payload->>'matchId'=$1
		AND e.status='active' AND e.fact_status IN ('confirmed','reconciled','revoked')
		AND o.payload->>'factStatus'=e.fact_status AND o.payload->>'factRevision'=e.fact_revision::text
		ORDER BY o.id LIMIT $2 FOR UPDATE OF o SKIP LOCKED`, matchID, limit)
	if err != nil {
		return result, err
	}
	eligible := []int64{}
	for rows.Next() {
		var identifier int64
		if err := rows.Scan(&identifier); err != nil {
			rows.Close()
			return result, err
		}
		eligible = append(eligible, identifier)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return result, err
	}
	rows.Close()
	for _, identifier := range eligible {
		if _, err := transaction.Exec(ctx, `UPDATE outbox_messages SET status='pending',attempts=0,next_attempt_at=now(),last_error='',updated_at=now() WHERE id=$1`, identifier); err != nil {
			return result, err
		}
		result.Requeued++
	}
	return result, commitOwnedMutation(ctx, transaction, owned)
}

func (store *PostgresStore) RecoveryProjection(ctx context.Context, matchID string) (MatchConfig, []MatchEvent, Snapshot, error) {
	matchID = strings.TrimSpace(matchID)
	if err := ctx.Err(); err != nil {
		return MatchConfig{}, nil, Snapshot{}, err
	}
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return MatchConfig{}, nil, Snapshot{}, err
	}
	defer func() {
		rollbackCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = tx.Rollback(rollbackCtx)
	}()
	var config MatchConfig
	var kickoff *time.Time
	var integrityJSON []byte
	var updatedAt time.Time
	err = tx.QueryRow(ctx, `
		SELECT home_team, away_team, competition, kickoff, integrity, lifecycle, updated_at
		FROM matches WHERE id = $1
	`, matchID).Scan(&config.HomeTeam, &config.AwayTeam, &config.Competition, &kickoff, &integrityJSON, &config.Lifecycle, &updatedAt)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return MatchConfig{}, nil, Snapshot{}, fmt.Errorf("recovery config: %w", err)
	}
	if kickoff != nil {
		config.Kickoff = kickoff.UTC().Format(time.RFC3339)
	}
	if len(integrityJSON) > 0 {
		if err := json.Unmarshal(integrityJSON, &config.Integrity); err != nil {
			return MatchConfig{}, nil, Snapshot{}, fmt.Errorf("recovery integrity: %w", err)
		}
	}
	if !updatedAt.IsZero() {
		config.UpdatedAt = updatedAt.UTC().Format(time.RFC3339Nano)
	}
	config = normalizeConfig(matchID, config)
	events, err := store.eventsInTransaction(ctx, tx, matchID, true)
	if err != nil {
		return MatchConfig{}, nil, Snapshot{}, fmt.Errorf("recovery events: %w", err)
	}
	clock := defaultMatchClock(matchID)
	var anchorAt *time.Time
	err = tx.QueryRow(ctx, `
		SELECT period, elapsed_seconds, running, anchor_at, source, version, updated_at
		FROM match_clocks WHERE match_id = $1
	`, matchID).Scan(&clock.Period, &clock.ElapsedSeconds, &clock.Running, &anchorAt, &clock.Source, &clock.Version, &clock.UpdatedAt)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return MatchConfig{}, nil, Snapshot{}, fmt.Errorf("recovery clock: %w", err)
	}
	clock.AnchorAt = anchorAt
	clock = normalizeMatchClock(matchID, clock)
	if err := tx.Commit(ctx); err != nil {
		return MatchConfig{}, nil, Snapshot{}, err
	}
	store.mu.RLock()
	enabled, observer := store.projectedReads, store.projectionAudit
	store.mu.RUnlock()
	input := FactLedgerProjectInput{MatchID: matchID, Events: events, Config: config, Clock: clock, Now: time.Now().UTC()}
	projection := resolvePublicProjection(input, enabled, observer)
	if err := ctx.Err(); err != nil {
		return MatchConfig{}, nil, Snapshot{}, err
	}
	return config, projection.Events, projection.Snapshot, nil
}
