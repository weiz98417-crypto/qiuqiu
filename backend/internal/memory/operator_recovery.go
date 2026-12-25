package memory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

var ErrRecoveryConflict = errors.New("memory recovery is not allowed in the current state")

type backlogEntryRecoveryStore interface {
	BacklogByID(context.Context, int64) (BacklogEntry, error)
	RequeueBacklog(context.Context, int64, string) error
}

type BacklogRecoveryItem struct {
	ID          int64     `json:"id"`
	Status      string    `json:"status"`
	Attempts    int       `json:"attempts"`
	NextAttempt time.Time `json:"nextAttempt"`
}

func (queue *Queue) BacklogRecoveryItems(ctx context.Context, userID string) ([]BacklogRecoveryItem, error) {
	if queue == nil || queue.backlog == nil {
		return []BacklogRecoveryItem{}, nil
	}
	reader, supported := queue.backlog.(interface {
		BacklogRecoveryItems(context.Context, string) ([]BacklogRecoveryItem, error)
	})
	if !supported {
		return []BacklogRecoveryItem{}, nil
	}
	items := []BacklogRecoveryItem{}
	err := queue.withUserBarrier(ctx, userID, func(guarded context.Context) error {
		var err error
		items, err = reader.BacklogRecoveryItems(guarded, userID)
		return err
	})
	return items, err
}

func (queue *Queue) RecoverBacklogEntry(ctx context.Context, userID string, identifier int64) (BacklogRecovery, error) {
	if queue == nil || queue.backlog == nil {
		return BacklogRecovery{}, ErrNotSupported
	}
	store, supported := queue.backlog.(backlogEntryRecoveryStore)
	if !supported {
		return BacklogRecovery{}, ErrNotSupported
	}
	if !queue.adapter.Configured() {
		return BacklogRecovery{}, ErrUnavailable
	}
	if !queue.backlogMu.TryLock() {
		return BacklogRecovery{}, ErrRecoveryConflict
	}
	defer queue.backlogMu.Unlock()
	var entry BacklogEntry
	err := queue.withUserBarrier(ctx, userID, func(guarded context.Context) error {
		var err error
		entry, err = store.BacklogByID(guarded, identifier)
		if err != nil {
			return err
		}
		if entry.UserID != userID || !json.Valid(entry.Payload) || (entry.Status != "failed" && entry.Status != "pending") {
			return ErrRecoveryConflict
		}
		return nil
	})
	if err != nil {
		return BacklogRecovery{}, err
	}
	replay := func(replayCtx context.Context) error {
		current, err := store.BacklogByID(replayCtx, identifier)
		if err != nil {
			return err
		}
		if current.UserID != userID || !json.Valid(current.Payload) || (current.Status != "failed" && current.Status != "pending") {
			return ErrRecoveryConflict
		}
		entry = current
		if err := store.RequeueBacklog(replayCtx, identifier, userID); err != nil {
			return err
		}
		entry.Attempts = 0
		if err := queue.replayBacklogEntry(replayCtx, entry); err != nil {
			queue.failBacklog(replayCtx, entry, err)
			return err
		}
		return nil
	}
	var replayErr error
	if guardedStore, ok := queue.backlog.(interface {
		WithBacklogRecovery(context.Context, int64, func(context.Context) error) error
	}); ok {
		replayErr = guardedStore.WithBacklogRecovery(ctx, identifier, func(guarded context.Context) error {
			return queue.withUserBarrier(guarded, userID, replay)
		})
	} else {
		replayErr = queue.withUserBarrier(ctx, userID, replay)
	}
	if replayErr != nil {
		return BacklogRecovery{}, replayErr
	}
	queue.backlogPending.Add(-1)
	kind, importance, sequence := decodeMomentFields(entry.Payload)
	queue.recordAudit(ctx, ExtractionAudit{
		MomentID: fmt.Sprintf("backlog:%d", entry.ID), UserID: entry.UserID, Kind: kind,
		Importance: importance, LedgerSequence: sequence, ReasonCode: ReasonReplayedFromBacklog,
		CreatedAt: time.Now().UTC(),
	})
	return BacklogRecovery{Requested: 1, Replayed: 1}, nil
}

type ReflectionRecoveryStatus struct {
	TaskID      string    `json:"taskId"`
	Status      string    `json:"status"`
	ReasonCode  string    `json:"reasonCode"`
	NextAttempt time.Time `json:"nextAttempt,omitempty"`
	Retryable   bool      `json:"retryable"`
}

type reflectionRecoveryStore interface {
	ReflectionRecoveryStatus(context.Context, string) (ReflectionRecoveryStatus, error)
	RecoverReflectionTask(context.Context, string, string, time.Time) error
}

func decodeReflectionRecoveryState(payload []byte) (reflectionUserState, error) {
	state := newReflectionUserState()
	err := json.Unmarshal(payload, &state)
	return state, err
}

func reflectionRecoveryStatus(state reflectionUserState, now time.Time) ReflectionRecoveryStatus {
	if state.Task == nil {
		return ReflectionRecoveryStatus{Status: "no_pending_task"}
	}
	task := state.Task
	status := "retryable"
	if task.LeaseUntil.After(now) {
		status = "in_progress"
	}
	if task.ReviewRejected {
		status = "review_rejected"
	}
	return ReflectionRecoveryStatus{TaskID: task.ID, Status: status, ReasonCode: task.ReasonCode, NextAttempt: task.NextAttempt, Retryable: status == "retryable"}
}

func (state *reflectionUserState) recover(taskID string, now time.Time) error {
	status := reflectionRecoveryStatus(*state, now)
	if status.TaskID != taskID || !status.Retryable {
		return ErrRecoveryConflict
	}
	state.Task.NextAttempt = now
	return nil
}

func (store *MemoryReflectionStore) ReflectionRecoveryStatus(_ context.Context, userID string) (ReflectionRecoveryStatus, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	return reflectionRecoveryStatus(store.users[userID], time.Now().UTC()), nil
}

func (store *MemoryReflectionStore) RecoverReflectionTask(_ context.Context, userID, taskID string, now time.Time) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	state := store.users[userID]
	if err := state.recover(taskID, now); err != nil {
		return err
	}
	store.users[userID] = state
	return nil
}

func (records *PostgresRecords) ReflectionRecoveryStatus(ctx context.Context, userID string) (ReflectionRecoveryStatus, error) {
	var payload []byte
	err := records.pool.QueryRow(ctx, `SELECT state FROM memory_reflection_state WHERE user_id=$1`, userID).Scan(&payload)
	if errors.Is(err, pgx.ErrNoRows) {
		return ReflectionRecoveryStatus{Status: "no_pending_task"}, nil
	}
	if err != nil {
		return ReflectionRecoveryStatus{}, err
	}
	state, err := decodeReflectionRecoveryState(payload)
	if err != nil {
		return ReflectionRecoveryStatus{}, err
	}
	return reflectionRecoveryStatus(state, time.Now().UTC()), nil
}

func (records *PostgresRecords) RecoverReflectionTask(ctx context.Context, userID, taskID string, now time.Time) error {
	return records.mutateReflection(ctx, userID, func(state *reflectionUserState, _ pgx.Tx) error {
		return state.recover(taskID, now)
	})
}

func (queue *Queue) ReflectionRecoveryStatus(ctx context.Context, userID string) (ReflectionRecoveryStatus, error) {
	if queue == nil {
		return ReflectionRecoveryStatus{Status: "unavailable"}, ErrNotSupported
	}
	store, ok := queue.reflectionStore.(reflectionRecoveryStore)
	if !ok {
		return ReflectionRecoveryStatus{Status: "unavailable"}, ErrNotSupported
	}
	var result ReflectionRecoveryStatus
	err := queue.withUserBarrier(ctx, userID, func(guarded context.Context) error {
		var err error
		result, err = store.ReflectionRecoveryStatus(guarded, userID)
		return err
	})
	return result, err
}

func (queue *Queue) RecoverReflection(ctx context.Context, userID, taskID string) (ReflectionResult, error) {
	if queue == nil {
		return ReflectionResult{}, ErrNotSupported
	}
	store, ok := queue.reflectionStore.(reflectionRecoveryStore)
	if !ok {
		return ReflectionResult{}, ErrNotSupported
	}
	if !queue.adapter.Configured() {
		return ReflectionResult{}, ErrUnavailable
	}
	var task ReflectionTask
	var claimed bool
	now := time.Now().UTC()
	err := queue.withUserBarrier(ctx, userID, func(guarded context.Context) error {
		if err := store.RecoverReflectionTask(guarded, userID, taskID, now); err != nil {
			return err
		}
		var claimErr error
		task, claimed, claimErr = queue.reflectionStore.ClaimReflection(guarded, userID, "", "", now)
		return claimErr
	})
	if err != nil {
		return ReflectionResult{}, err
	}
	if !claimed || task.ID != taskID {
		return ReflectionResult{}, ErrRecoveryConflict
	}
	_, result, err := queue.executeReflection(ctx, task, now)
	return result, err
}
