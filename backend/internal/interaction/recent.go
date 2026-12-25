package interaction

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// RecentLedger is a bounded, newest-first view of retained interactions.
type RecentLedger interface {
	ListRecent(context.Context, int) ([]Event, error)
}

func recentLimit(limit int) int {
	if limit < 1 || limit > 200 {
		return 200
	}
	return limit
}

func (ledger *MemoryLedger) ListRecent(_ context.Context, limit int) ([]Event, error) {
	ledger.mu.Lock()
	defer ledger.mu.Unlock()
	now := time.Now().UTC()
	events := []Event{}
	for _, event := range ledger.byID {
		if event.ExpiresAt.IsZero() || event.ExpiresAt.After(now) {
			events = append(events, event)
		}
	}
	sortInteractionEvents(events)
	limit = recentLimit(limit)
	result := make([]Event, 0, min(limit, len(events)))
	for i := len(events) - 1; i >= 0 && len(result) < limit; i-- {
		result = append(result, events[i])
	}
	return result, nil
}

func (ledger *PostgresLedger) ListRecent(ctx context.Context, limit int) ([]Event, error) {
	tx, err := ledger.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	rows, err := tx.Query(ctx, `SELECT id FROM interaction_ledger i
 WHERE (expires_at IS NULL OR expires_at>now())
 AND NOT EXISTS (SELECT 1 FROM privacy_tombstones p WHERE p.user_id=i.user_id)
 ORDER BY created_at DESC,id DESC LIMIT $1`, recentLimit(limit))
	if err != nil {
		return nil, err
	}
	identifiers := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		identifiers = append(identifiers, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	events := make([]Event, 0, len(identifiers))
	for _, id := range identifiers {
		event, err := getInteractionEvent(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		events = append(events, event)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return events, nil
}
