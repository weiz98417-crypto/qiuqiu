package memory

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"

	"qiuqiu/internal/privacy"
)

func (records *PostgresRecords) mutateReflection(ctx context.Context, userID string, mutate func(*reflectionUserState, pgx.Tx) error) error {
	if records == nil || records.pool == nil {
		return ErrUnavailable
	}
	transaction, err := records.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer transaction.Rollback(ctx)
	if _, err := transaction.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, "memory:reflection:"+userID); err != nil {
		return err
	}
	if err := privacy.CheckDeletionTx(ctx, transaction, userID); err != nil {
		return err
	}
	state := newReflectionUserState()
	var payload []byte
	err = transaction.QueryRow(ctx, `SELECT state FROM memory_reflection_state WHERE user_id=$1 FOR UPDATE`, userID).Scan(&payload)
	if err != nil && err != pgx.ErrNoRows {
		return err
	}
	if err == nil {
		if err := json.Unmarshal(payload, &state); err != nil {
			return err
		}
	}
	if err := mutate(&state, transaction); err != nil {
		return err
	}
	payload, err = json.Marshal(state)
	if err != nil {
		return err
	}
	if _, err := transaction.Exec(ctx, `INSERT INTO memory_reflection_state(user_id,state) VALUES($1,$2) ON CONFLICT(user_id) DO UPDATE SET state=excluded.state,updated_at=now()`, userID, payload); err != nil {
		return err
	}
	return transaction.Commit(ctx)
}

func (records *PostgresRecords) AddReflectionMoment(ctx context.Context, moment Moment) error {
	return records.mutateReflection(ctx, moment.UserID, func(state *reflectionUserState, _ pgx.Tx) error {
		state.add(moment)
		return nil
	})
}

func (records *PostgresRecords) ReflectionUsers(ctx context.Context) ([]string, error) {
	if records == nil || records.pool == nil {
		return nil, ErrUnavailable
	}
	rows, err := records.pool.Query(ctx, `SELECT user_id FROM memory_reflection_state ORDER BY user_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	users := []string{}
	for rows.Next() {
		var userID string
		if err := rows.Scan(&userID); err != nil {
			return nil, err
		}
		users = append(users, userID)
	}
	return users, rows.Err()
}

func (records *PostgresRecords) EndReflectionMatch(ctx context.Context, matchID string, endedAt time.Time) error {
	if records == nil || records.pool == nil {
		return ErrUnavailable
	}
	_, err := records.pool.Exec(ctx, `INSERT INTO memory_reflection_match_ends(match_id,ended_at) VALUES($1,$2) ON CONFLICT(match_id) DO NOTHING`, matchID, endedAt)
	return err
}

func (records *PostgresRecords) ClaimReflection(ctx context.Context, userID, matchID, trigger string, now time.Time) (ReflectionTask, bool, error) {
	var task ReflectionTask
	var claimed bool
	err := records.mutateReflection(ctx, userID, func(state *reflectionUserState, transaction pgx.Tx) error {
		rows, err := transaction.Query(ctx, `SELECT match_id,ended_at FROM memory_reflection_match_ends`)
		if err != nil {
			return err
		}
		ended := map[string]time.Time{}
		for rows.Next() {
			var endedMatch string
			var endedAt time.Time
			if err := rows.Scan(&endedMatch, &endedAt); err != nil {
				rows.Close()
				return err
			}
			ended[endedMatch] = endedAt
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		task, claimed = state.claim(userID, matchID, trigger, now, ended)
		return nil
	})
	return task, claimed, err
}

func (records *PostgresRecords) FinishReflection(ctx context.Context, task ReflectionTask, audit ReflectionAudit) error {
	return records.mutateReflection(ctx, task.UserID, func(state *reflectionUserState, transaction pgx.Tx) error {
		if state.Task == nil {
			var exists bool
			if err := transaction.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM memory_reflection_audit WHERE run_key=$1)`, task.ID).Scan(&exists); err != nil {
				return err
			}
			if exists {
				return nil
			}
		}
		if err := state.finish(task); err != nil {
			return err
		}
		cited, err := json.Marshal(audit.CitedSequences)
		if err != nil {
			return err
		}
		_, err = transaction.Exec(ctx, `INSERT INTO memory_reflection_audit(run_key,user_id,match_id,trigger_kind,insight,cited_sequences,status,detail,created_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9) ON CONFLICT(run_key) WHERE run_key<>'' DO NOTHING`, task.ID, task.UserID, task.MatchID, task.Trigger, audit.Insight, cited, audit.Status, audit.Detail, audit.CreatedAt)
		return err
	})
}

func (records *PostgresRecords) RetryReflection(ctx context.Context, task ReflectionTask, reasonCode string, next time.Time) error {
	return records.mutateReflection(ctx, task.UserID, func(state *reflectionUserState, _ pgx.Tx) error {
		return state.retry(task, reasonCode, next)
	})
}

func (records *PostgresRecords) CheckpointReflection(ctx context.Context, task ReflectionTask, step string, rejected bool) error {
	return records.mutateReflection(ctx, task.UserID, func(state *reflectionUserState, _ pgx.Tx) error {
		return state.checkpoint(task, step, rejected)
	})
}

func (records *PostgresRecords) ForgetReflectionUser(ctx context.Context, userID string) error {
	if records == nil || records.pool == nil {
		return ErrUnavailable
	}
	_, err := records.pool.Exec(ctx, `DELETE FROM memory_reflection_state WHERE user_id=$1`, userID)
	return err
}

func (records *PostgresRecords) ReflectionAudits(ctx context.Context, userID string) ([]ReflectionAudit, error) {
	if records == nil || records.pool == nil {
		return nil, ErrUnavailable
	}
	rows, err := records.pool.Query(ctx, `SELECT run_key,user_id,match_id,trigger_kind,insight,cited_sequences,status,detail,created_at FROM memory_reflection_audit WHERE user_id=$1 ORDER BY id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	audits := []ReflectionAudit{}
	for rows.Next() {
		var audit ReflectionAudit
		var cited []byte
		if err := rows.Scan(&audit.RunKey, &audit.UserID, &audit.MatchID, &audit.Trigger, &audit.Insight, &cited, &audit.Status, &audit.Detail, &audit.CreatedAt); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(cited, &audit.CitedSequences); err != nil {
			return nil, err
		}
		audits = append(audits, audit)
	}
	return audits, rows.Err()
}

var _ ReflectionStore = (*PostgresRecords)(nil)
