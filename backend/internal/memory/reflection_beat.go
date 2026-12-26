package memory

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"qiuqiu/internal/privacy"
)

func reflectionDeleted(err error) bool {
	return errors.Is(err, privacy.ErrDataDeleted) || errors.Is(err, privacy.ErrDeletionInProgress)
}

func (queue *Queue) ReflectionBeat(ctx context.Context, now time.Time) ([]ReflectionResult, error) {
	if queue == nil || queue.reflectionStore == nil || !queue.adapter.Configured() {
		return nil, ErrUnavailable
	}
	startedAt := time.Now()
	if queue.reflectionSource != nil {
		moments, err := queue.reflectionSource(ctx)
		if err != nil {
			return nil, err
		}
		for _, moment := range moments {
			if err := queue.withUserBarrier(ctx, moment.UserID, func(guarded context.Context) error {
				return queue.reflectionStore.AddReflectionMoment(guarded, moment)
			}); err != nil && !reflectionDeleted(err) {
				return nil, err
			}
		}
	}
	if queue.reflectionMatchSource != nil {
		matches, err := queue.reflectionMatchSource(ctx)
		if err != nil {
			return nil, err
		}
		for _, matchID := range matches {
			if err := queue.reflectionStore.EndReflectionMatch(ctx, matchID, now); err != nil {
				return nil, err
			}
		}
	}
	if queue.reflectionSourceCommit != nil {
		if err := queue.reflectionSourceCommit(ctx); err != nil {
			return nil, err
		}
	}
	for {
		select {
		case item := <-queue.items:
			queue.process(ctx, item)
		default:
			goto drained
		}
	}
drained:
	queue.pendingMu.Lock()
	ended := make(map[string]time.Time, len(queue.recentMatchEnds))
	for matchID, endedAt := range queue.recentMatchEnds {
		ended[matchID] = endedAt
	}
	queue.pendingMu.Unlock()
	for matchID, endedAt := range ended {
		if err := queue.reflectionStore.EndReflectionMatch(ctx, matchID, endedAt); err != nil {
			return nil, err
		}
		queue.pendingMu.Lock()
		delete(queue.recentMatchEnds, matchID)
		queue.pendingMu.Unlock()
	}
	users, err := queue.reflectionStore.ReflectionUsers(ctx)
	if err != nil {
		return nil, err
	}
	results := []ReflectionResult{}
	var beatErrors []error
	for _, userID := range users {
		var task ReflectionTask
		var claimed bool
		var claimedAt time.Time
		err := queue.withUserBarrier(ctx, userID, func(guarded context.Context) error {
			var claimErr error
			claimedAt = now.Add(time.Since(startedAt))
			task, claimed, claimErr = queue.reflectionStore.ClaimReflection(guarded, userID, "", "", claimedAt)
			return claimErr
		})
		if reflectionDeleted(err) {
			continue
		}
		if err != nil {
			beatErrors = append(beatErrors, err)
			continue
		}
		if !claimed {
			continue
		}
		_, result, taskErr := queue.executeReflection(ctx, task, claimedAt)
		if taskErr != nil {
			if reflectionDeleted(taskErr) {
				continue
			}
			beatErrors = append(beatErrors, taskErr)
			continue
		}
		results = append(results, result)
	}
	return results, errors.Join(beatErrors...)
}

func (queue *Queue) executeReflection(ctx context.Context, task ReflectionTask, now time.Time) (Portrait, ReflectionResult, error) {
	beatCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	portrait := Portrait{}
	status := "refreshed"
	if task.ReviewRejected {
		status = "review_rejected"
	}
	reasonCode := ""
	err := queue.withUserBarrier(beatCtx, task.UserID, func(guarded context.Context) error {
		for index, moment := range task.Moments {
			step := "observe:" + task.MaterialIDs[index]
			if task.Steps[step] || moment.Importance < MinExtractionImportance {
				continue
			}
			if err := queue.adapter.Observe(guarded, moment); err != nil {
				reasonCode = "observe_failed"
				return err
			}
			if err := queue.reflectionStore.CheckpointReflection(guarded, task, step, false); err != nil {
				reasonCode = "checkpoint_failed"
				return err
			}
		}
		if !task.Steps["flush"] {
			if err := queue.adapter.Flush(guarded, task.UserID); err != nil {
				reasonCode = "flush_failed"
				return err
			}
			if err := queue.reflectionStore.CheckpointReflection(guarded, task, "flush", false); err != nil {
				reasonCode = "checkpoint_failed"
				return err
			}
		}
		if queue.maintainer != nil {
			for index, moment := range task.Moments {
				step := "claim:" + task.MaterialIDs[index]
				if moment.Kind != MomentUserFact || task.Steps[step] {
					continue
				}
				decision, err := queue.maintainer.Consolidate(context.WithValue(guarded, reflectionReviewKey{}, true), task.UserID, PortraitClaim{Topic: PortraitClaimTopic, SubTopic: PortraitClaimSubTopic, Content: moment.Content})
				if err != nil {
					reasonCode = "portrait_update_failed"
					return err
				}
				if strings.HasPrefix(decision.Reason, "writeback_rejected:") {
					status = "review_rejected"
				}
				if err := queue.reflectionStore.CheckpointReflection(guarded, task, step, strings.HasPrefix(decision.Reason, "writeback_rejected:")); err != nil {
					reasonCode = "checkpoint_failed"
					return err
				}
			}
		}
		// Renew claims before sealing aged entries. The sweep is idempotent
		// and remains best-effort when a reflection resumes from checkpoints.
		queue.decayPortraitEntries(guarded, task.UserID)
		var portraitErr error
		portrait, portraitErr = queue.adapter.Portrait(guarded, task.UserID)
		if portraitErr != nil {
			reasonCode = "profile_unavailable"
			return portraitErr
		}
		return nil
	})
	if err != nil {
		if !reflectionDeleted(err) {
			if reasonCode == "" {
				reasonCode = "adapter_failed"
			}
			retryCtx, retryCancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
			defer retryCancel()
			if retryErr := queue.reflectionStore.RetryReflection(retryCtx, task, reasonCode, now.Add(BacklogRetryDelay(task.Attempts))); retryErr != nil {
				return Portrait{}, ReflectionResult{}, errors.Join(err, retryErr)
			}
		}
		return Portrait{}, ReflectionResult{}, err
	}
	cited := []int64{}
	seen := map[int64]bool{}
	for _, moment := range task.Moments {
		if moment.LedgerSequence > 0 && !seen[moment.LedgerSequence] {
			cited = append(cited, moment.LedgerSequence)
			seen[moment.LedgerSequence] = true
		}
	}
	sort.Slice(cited, func(left, right int) bool { return cited[left] < cited[right] })
	audit := ReflectionAudit{RunKey: task.ID, UserID: task.UserID, MatchID: task.MatchID, Trigger: task.Trigger, Insight: firstPortraitLines(portrait.Block), CitedSequences: cited, Status: status, CreatedAt: now}
	if err := queue.withUserBarrier(beatCtx, task.UserID, func(guarded context.Context) error {
		return queue.reflectionStore.FinishReflection(guarded, task, audit)
	}); err != nil {
		return Portrait{}, ReflectionResult{}, err
	}
	return portrait, ReflectionResult{TaskID: task.ID, UserID: task.UserID, MatchID: task.MatchID, Trigger: task.Trigger, Status: status}, nil
}
