package matchstate

import "context"

// Ping verifies PostgreSQL connectivity for readiness checks.
func (s *PostgresStore) Ping(ctx context.Context) error {
	if s == nil || s.pool == nil {
		return nil
	}
	return s.pool.Ping(ctx)
}
