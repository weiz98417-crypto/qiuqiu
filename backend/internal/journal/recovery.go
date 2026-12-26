package journal

import (
	"context"
	"errors"
	"fmt"
	"time"

	"qiuqiu/internal/privacy"
)

type GenerationTask struct {
	ID               string
	UserID           string
	MatchID          string
	ReflectionStatus string
	LeaseID          string
}

func (store *PostgresStore) RecoverTasks(ctx context.Context) error {
	_, err := store.pool.Exec(ctx, `INSERT INTO journal_generation_tasks(id,user_id,match_id,reflection_status)
	SELECT run_key,user_id,match_id,status FROM memory_reflection_audit a
	WHERE trigger_kind='post_match' AND status IN ('refreshed','review_rejected') AND match_id<>''
	AND NOT EXISTS(SELECT 1 FROM privacy_tombstones p WHERE p.user_id=a.user_id)
	ON CONFLICT (user_id,match_id) DO NOTHING`)
	return err
}

func (store *PostgresStore) ClaimTasks(ctx context.Context, limit int) ([]GenerationTask, error) {
	leaseID := privacy.NewJobID()
	rows, err := store.pool.Query(ctx, `WITH due AS (
	SELECT id FROM journal_generation_tasks t WHERE status='pending' AND next_attempt_at<=now()
	AND (lease_until IS NULL OR lease_until<=now())
	AND NOT EXISTS(SELECT 1 FROM privacy_tombstones p WHERE p.user_id=t.user_id)
	ORDER BY next_attempt_at LIMIT $1 FOR UPDATE SKIP LOCKED
	) UPDATE journal_generation_tasks t SET lease_id=$2,lease_until=now()+interval '45 seconds',attempts=attempts+1
	FROM due WHERE t.id=due.id RETURNING t.id,t.user_id,t.match_id,t.reflection_status`, limit, leaseID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []GenerationTask{}
	for rows.Next() {
		task := GenerationTask{LeaseID: leaseID}
		if err := rows.Scan(&task.ID, &task.UserID, &task.MatchID, &task.ReflectionStatus); err != nil {
			return nil, err
		}
		items = append(items, task)
	}
	return items, rows.Err()
}

func (store *PostgresStore) CompleteTask(ctx context.Context, task GenerationTask, eligible bool) error {
	status, reason := "completed", "generated"
	if !eligible {
		status, reason = "skipped", "no_match_material"
	}
	tag, err := store.pool.Exec(ctx, `UPDATE journal_generation_tasks SET status=$3,reason_code=$4,completed_at=now(),lease_id='',lease_until=NULL WHERE id=$1 AND lease_id=$2`, task.ID, task.LeaseID, status, reason)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return errors.New("journal lease lost")
	}
	return nil
}

func (store *PostgresStore) RetryTask(ctx context.Context, task GenerationTask) error {
	_, err := store.pool.Exec(ctx, `UPDATE journal_generation_tasks SET reason_code='generation_failed',lease_id='',lease_until=NULL,next_attempt_at=now()+interval '10 seconds' WHERE id=$1 AND lease_id=$2`, task.ID, task.LeaseID)
	return err
}

func (store *PostgresStore) PurgeUser(ctx context.Context, userID string) error {
	_, err := store.pool.Exec(ctx, `DELETE FROM journal_entries WHERE user_id=$1`, userID)
	return err
}

func (store *PostgresStore) RunRecovery(ctx context.Context, generate func(context.Context, string, string) (bool, error)) error {
	if err := store.RecoverTasks(ctx); err != nil {
		return err
	}
	tasks, err := store.ClaimTasks(ctx, 1)
	if err != nil {
		return err
	}
	for _, task := range tasks {
		jobCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		eligible, generationErr := generate(jobCtx, task.UserID, task.MatchID)
		if generationErr == nil {
			generationErr = store.CompleteTask(jobCtx, task, eligible)
		}
		cancel()
		if generationErr != nil {
			if errors.Is(generationErr, privacy.ErrDataDeleted) || errors.Is(generationErr, privacy.ErrDeletionInProgress) {
				continue
			}
			if err := store.RetryTask(ctx, task); err != nil {
				return fmt.Errorf("journal retry: %w", err)
			}
		}
	}
	return nil
}
