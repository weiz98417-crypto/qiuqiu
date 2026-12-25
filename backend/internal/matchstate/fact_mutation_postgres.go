package matchstate

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// Callers hold the match mutation lock, so this waterline includes every
// committed parent publication and legacy fact mutation for this match.
func matchFactVersionInTransaction(ctx context.Context, tx pgx.Tx, matchID string) (int64, error) {
	var version int64
	err := tx.QueryRow(ctx, `SELECT GREATEST(
		COALESCE((SELECT MAX(recorded_sequence) FROM match_events WHERE match_id=$1),0),
		COALESCE((SELECT MAX(fact_version) FROM composition_commands WHERE match_id=$1),0),
		COALESCE((SELECT version FROM match_fact_versions WHERE match_id=$1),0)
	)`, matchID).Scan(&version)
	return version, err
}

func persistMatchFactVersion(ctx context.Context, tx pgx.Tx, matchID string, version int64) error {
	_, err := tx.Exec(ctx, `INSERT INTO match_fact_versions(match_id,version) VALUES($1,$2)
		ON CONFLICT(match_id) DO UPDATE SET version=GREATEST(match_fact_versions.version, EXCLUDED.version)`, matchID, version)
	return err
}
