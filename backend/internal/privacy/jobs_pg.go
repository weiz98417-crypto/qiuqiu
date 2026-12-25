package privacy

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

func (store *PostgresStore) Ping(ctx context.Context) error {
	if err := store.pool.Ping(ctx); err != nil {
		return err
	}
	return store.lockPool.Ping(ctx)
}

func (store *PostgresStore) withExternalLock(ctx context.Context, userID string, operation func(context.Context) error) error {
	connection, err := store.lockPool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer connection.Release()
	if _, err := connection.Exec(ctx, `SELECT pg_advisory_lock(hashtextextended('privacy-external:' || $1,0))`, userID); err != nil {
		return err
	}
	defer func() {
		unlockCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := connection.Exec(unlockCtx, `SELECT pg_advisory_unlock(hashtextextended('privacy-external:' || $1,0))`, userID); err != nil {
			_ = connection.Conn().Close(unlockCtx)
		}
	}()
	return operation(ctx)
}

func (store *PostgresStore) WithUser(ctx context.Context, userID string, operation func(context.Context) error) error {
	return store.withExternalLock(ctx, userID, func(guarded context.Context) error {
		if err := CheckDeletion(guarded, store.pool, userID); err != nil {
			return err
		}
		return operation(guarded)
	})
}

func (store *PostgresStore) DueDeletions(ctx context.Context, limit int) ([]DeletionJob, error) {
	leaseID := NewJobID()
	rows, err := store.pool.Query(ctx, `WITH due AS (
		SELECT user_id FROM privacy_tombstones WHERE status IN ('pending','failed')
		AND next_attempt_at <= now() AND (lease_until IS NULL OR lease_until <= now())
		ORDER BY next_attempt_at LIMIT $1 FOR UPDATE SKIP LOCKED
	) UPDATE privacy_tombstones p SET status='pending', attempts=p.attempts+1,
	lease_id=$2,lease_until=now()+interval '2 minutes',phase='cleaning'
	FROM due WHERE p.user_id=due.user_id
	RETURNING p.user_id,p.job_id,p.requested_at,p.attempts`, limit, leaseID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	jobs := []DeletionJob{}
	for rows.Next() {
		job := DeletionJob{Status: Status{Status: "pending", Scope: "all", Phase: "cleaning", Reason: "user_request"}, LeaseID: leaseID}
		if err := rows.Scan(&job.UserID, &job.JobID, &job.RequestedAt, &job.Attempts); err != nil {
			return nil, err
		}
		jobs = append(jobs, job)
	}
	return jobs, rows.Err()
}

func (store *PostgresStore) PurgeLocal(ctx context.Context, userID string) error {
	transaction, err := store.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer transaction.Rollback(ctx)
	if err := LockUserTx(ctx, transaction, userID); err != nil {
		return err
	}
	var status string
	if err := transaction.QueryRow(ctx, `SELECT status FROM privacy_tombstones WHERE user_id=$1`, userID).Scan(&status); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}
	for _, table := range userTables {
		var exists bool
		if err := transaction.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, table).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			continue
		}
		if _, err := transaction.Exec(ctx, fmt.Sprintf(`DELETE FROM %s WHERE user_id=$1`, pgx.Identifier{table}.Sanitize()), userID); err != nil {
			return err
		}
	}
	return transaction.Commit(ctx)
}

func (store *PostgresStore) FinishDeletion(ctx context.Context, job DeletionJob) error {
	result, err := store.pool.Exec(ctx, `UPDATE privacy_tombstones SET status='completed',phase='online_complete',
	completed_at=now(),updated_at=now(),reason='user_request',error='',lease_id='',lease_until=NULL
	WHERE user_id=$1 AND lease_id=$2 AND status='pending'`, job.UserID, job.LeaseID)
	if err != nil {
		return err
	}
	if result.RowsAffected() != 1 {
		return errors.New("deletion lease lost")
	}
	return nil
}

func (store *PostgresStore) RetryDeletion(ctx context.Context, job DeletionJob, code string) error {
	_, err := store.pool.Exec(ctx, `UPDATE privacy_tombstones SET status='failed',error=$3,
	lease_id='',lease_until=NULL,next_attempt_at=now()+interval '10 seconds',updated_at=now()
	WHERE user_id=$1 AND lease_id=$2`, job.UserID, job.LeaseID, code)
	return err
}
