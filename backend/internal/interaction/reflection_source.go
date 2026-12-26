package interaction

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

type RecoveryLedger interface {
	RecoveryEvents(context.Context, string, int) (Page, error)
}

func (ledger *MemoryLedger) RecoveryEvents(ctx context.Context, encodedCursor string, requestedLimit int) (Page, error) {
	if err := ctx.Err(); err != nil {
		return Page{}, err
	}
	cursor, err := decodeInteractionCursor(encodedCursor)
	if err != nil {
		return Page{}, err
	}
	if ledger == nil {
		return Page{Events: []Event{}}, nil
	}
	limit := normalizePageLimit(requestedLimit)
	now := time.Now().UTC()
	ledger.mu.Lock()
	items := make([]Event, 0, len(ledger.byID))
	for _, event := range ledger.byID {
		if event.Kind != KindTurnPlanned || event.Stale || (!event.ExpiresAt.IsZero() && !event.ExpiresAt.After(now)) {
			continue
		}
		if cursor != nil && compareEventCursor(event, *cursor) <= 0 {
			continue
		}
		items = append(items, canonicalEvent(event))
	}
	ledger.mu.Unlock()
	sortInteractionEvents(items)
	return interactionPage(items, limit)
}

func (ledger *PostgresLedger) RecoveryEvents(ctx context.Context, encodedCursor string, requestedLimit int) (Page, error) {
	cursor, err := decodeInteractionCursor(encodedCursor)
	if err != nil {
		return Page{}, err
	}
	limit := normalizePageLimit(requestedLimit)
	transaction, err := ledger.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return Page{}, err
	}
	defer transaction.Rollback(ctx)
	query := `SELECT id FROM interaction_ledger
		WHERE kind = $1 AND stale = false AND (expires_at IS NULL OR expires_at > now())
		AND NOT EXISTS (SELECT 1 FROM privacy_tombstones p WHERE p.user_id = interaction_ledger.user_id)`
	args := []any{KindTurnPlanned}
	if cursor != nil {
		args = append(args, cursor.CreatedAt, cursor.Rank, cursor.ID)
		query += fmt.Sprintf(` AND (created_at, %s, id) > ($%d, $%d, $%d)`, interactionRankSQL, len(args)-2, len(args)-1, len(args))
	}
	args = append(args, limit+1)
	query += fmt.Sprintf(` ORDER BY created_at, %s, id LIMIT $%d`, interactionRankSQL, len(args))
	rows, err := transaction.Query(ctx, query, args...)
	if err != nil {
		return Page{}, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return Page{}, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return Page{}, err
	}
	events := make([]Event, 0, len(ids))
	for _, id := range ids {
		event, err := getInteractionEvent(ctx, transaction, id)
		if err != nil {
			return Page{}, err
		}
		events = append(events, event)
	}
	if err := transaction.Commit(ctx); err != nil {
		return Page{}, err
	}
	return interactionPage(events, limit)
}

var _ RecoveryLedger = (*MemoryLedger)(nil)
var _ RecoveryLedger = (*PostgresLedger)(nil)
