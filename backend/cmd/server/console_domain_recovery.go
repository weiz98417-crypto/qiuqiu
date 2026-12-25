package main

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"qiuqiu/internal/datasource"
	"qiuqiu/internal/matchstate"
	"qiuqiu/internal/memory"
	"qiuqiu/internal/operatorwrite"
	"qiuqiu/internal/privacy"
	"qiuqiu/internal/proactive"
)

type factOutboxRecovery interface {
	FactOutboxRecoveryStatus(context.Context, string) (matchstate.FactOutboxRecoveryStatus, error)
	RecoverFactOutbox(context.Context, string, int) (matchstate.FactOutboxRecoveryResult, error)
}

func (deps consoleAPI) addRecoveryContext(ctx context.Context, userID, matchID string, domains map[string]any) error {
	domains["deletion"] = map[string]any{"available": deps.privacy != nil, "guard": "existing incomplete deletion; completion still requires every participant"}
	domains["reflection"] = map[string]any{"available": deps.memories != nil, "guard": "same pending task and fixed material; deleted or review-rejected work cannot retry"}
	domains["fact_outbox"] = map[string]any{"available": false, "guard": "latest active fact revision, including retraction notifications"}
	if matchID != "" {
		if store, ok := deps.matches.(factOutboxRecovery); ok {
			status, err := store.FactOutboxRecoveryStatus(ctx, matchID)
			if err != nil {
				return err
			}
			domains["fact_outbox"] = map[string]any{"available": true, "pending": status.Pending, "failed": status.Failed, "retryable": status.Retryable}
		}
	}
	if userID == "" || deps.privacy == nil {
		return nil
	}
	status, err := deps.privacy.Status(ctx, userID)
	if err != nil {
		return err
	}
	domains["deletion"] = map[string]any{"available": true, "status": status.Status, "phase": status.Phase, "reasonCode": status.Error, "attempts": status.Attempts, "retryable": status.Status == "failed" || status.Status == "pending"}
	if status.Status != "active" {
		domains["reflection"] = map[string]any{"available": true, "status": "user_deleted", "retryable": false}
		domains["reminder"] = map[string]any{"available": true, "status": "user_deleted", "retryable": false, "items": []any{}}
		return nil
	}
	if deps.memories != nil {
		backlogItems, err := deps.memories.BacklogRecoveryItems(ctx, userID)
		if err != nil {
			return err
		}
		if domain, ok := domains["memory_backlog"].(map[string]any); ok {
			domain["items"] = backlogItems
		}
	}
	if deps.memories != nil {
		reflection, err := deps.memories.ReflectionRecoveryStatus(ctx, userID)
		if err != nil && !errors.Is(err, memory.ErrNotSupported) {
			if errors.Is(err, privacy.ErrDataDeleted) || errors.Is(err, privacy.ErrDeletionInProgress) {
				domains["reflection"] = map[string]any{"status": "user_deleted", "retryable": false}
				return nil
			}
			return err
		}
		domains["reflection"] = reflection
	}
	if deps.reminders != nil {
		return deps.privacy.WithUser(ctx, userID, func(guarded context.Context) error {
			reminders, err := deps.reminders.AllForUser(guarded, userID)
			if err != nil {
				return err
			}
			items := []map[string]any{}
			due, eligible, expired := 0, 0, 0
			now := time.Now().UTC()
			for _, reminder := range reminders {
				reason := proactive.RecoveryEligibility(reminder, now)
				if reason == proactive.RecoveryEligible {
					due++
					eligible++
				}
				if !reminder.ExpireAt.After(now) && reminder.Status != proactive.StatusDelivered {
					expired++
				}
				if len(items) >= 100 {
					continue
				}
				items = append(items, map[string]any{"id": reminder.ID, "matchId": reminder.MatchID, "status": reminder.Status, "reasonCode": reason, "retryable": reason == proactive.RecoveryEligible})
			}
			domains["reminder"] = map[string]any{"available": true, "items": items, "due": due, "eligible": eligible, "expired": expired}
			return nil
		})
	}
	return nil
}

func (deps consoleAPI) handleRecoverBacklogEntry(w http.ResponseWriter, r *http.Request) {
	operator, ok := operatorClaims(deps.authz, w, r)
	if !ok {
		return
	}
	userID := r.PathValue("userId")
	identifier, err := strconv.ParseInt(r.PathValue("entryId"), 10, 64)
	if err != nil || identifier < 1 {
		http.Error(w, "entryId required", http.StatusBadRequest)
		return
	}
	if deps.memories == nil {
		deps.appendAudit(operator, "recovery.memory_backlog.retry_entry.adapter_unavailable", "backlog:"+r.PathValue("entryId"))
		http.Error(w, "memory recovery unavailable", http.StatusNotImplemented)
		return
	}
	deps.executeRecoveryWrite(w, r, "recovery:backlog_entry:"+operatorName(operator), "recovery.memory_backlog.retry_entry", []byte("{}"), func(ctx context.Context) (operatorwrite.Response, error) {
		result, err := deps.memories.RecoverBacklogEntry(ctx, userID, identifier)
		if err != nil {
			return recoveryFailure(err)
		}
		return operatorwrite.JSONResponse(http.StatusOK, result)
	})
}

func recoveryFailure(err error) (operatorwrite.Response, error) {
	code, status := "domain_unavailable", http.StatusServiceUnavailable
	switch {
	case errors.Is(err, privacy.ErrDataDeleted), errors.Is(err, privacy.ErrDeletionInProgress):
		code, status = "user_deleted", http.StatusConflict
	case errors.Is(err, memory.ErrRecoveryConflict), errors.Is(err, privacy.ErrRecoveryNotAllowed):
		code, status = "state_not_retryable", http.StatusConflict
	case errors.Is(err, memory.ErrNotSupported):
		code, status = "adapter_unavailable", http.StatusNotImplemented
	case errors.Is(err, memory.ErrNotFound), errors.Is(err, privacy.ErrNotFound):
		code, status = "not_found", http.StatusNotFound
	}
	if status == http.StatusServiceUnavailable {
		return operatorwrite.Response{}, err
	}
	return operatorwrite.JSONResponse(status, map[string]string{"reasonCode": code})
}

func (deps consoleAPI) handleRecoverDeletion(w http.ResponseWriter, r *http.Request) {
	operator, ok := operatorClaims(deps.authz, w, r)
	if !ok {
		return
	}
	userID := strings.TrimSpace(r.PathValue("userId"))
	deps.executeRecoveryWrite(w, r, "recovery:deletion:"+operatorName(operator), "recovery.deletion.retry", []byte("{}"), func(ctx context.Context) (operatorwrite.Response, error) {
		if deps.privacy == nil {
			return recoveryFailure(memory.ErrNotSupported)
		}
		status, err := deps.privacy.RecoverDeletion(ctx, userID)
		if err != nil {
			return recoveryFailure(err)
		}
		return operatorwrite.JSONResponse(http.StatusAccepted, map[string]any{"status": status.Status, "phase": status.Phase})
	})
}

func (deps consoleAPI) handleRecoverReflection(w http.ResponseWriter, r *http.Request) {
	operator, ok := operatorClaims(deps.authz, w, r)
	if !ok {
		return
	}
	userID := strings.TrimSpace(r.PathValue("userId"))
	if deps.memories == nil {
		deps.appendAudit(operator, "recovery.reflection.retry.adapter_unavailable", "user:"+userID)
		http.Error(w, "memory recovery unavailable", http.StatusNotImplemented)
		return
	}
	var request struct {
		TaskID string `json:"taskId"`
	}
	body, err := decodeOperatorJSON(w, r, &request)
	if err != nil || strings.TrimSpace(request.TaskID) == "" {
		http.Error(w, "taskId required", http.StatusBadRequest)
		return
	}
	deps.executeRecoveryWrite(w, r, "recovery:reflection:"+operatorName(operator), "recovery.reflection.retry", body, func(ctx context.Context) (operatorwrite.Response, error) {
		result, err := deps.memories.RecoverReflection(ctx, userID, request.TaskID)
		if err != nil {
			return recoveryFailure(err)
		}
		return operatorwrite.JSONResponse(http.StatusOK, result)
	})
}

func (deps consoleAPI) handleRecoverReminder(w http.ResponseWriter, r *http.Request) {
	operator, ok := operatorClaims(deps.authz, w, r)
	if !ok {
		return
	}
	userID, reminderID := r.PathValue("userId"), r.PathValue("reminderId")
	deps.executeRecoveryWrite(w, r, "recovery:reminder:"+operatorName(operator), "recovery.reminder.retry", []byte("{}"), func(ctx context.Context) (operatorwrite.Response, error) {
		if deps.privacy == nil || deps.reminders == nil || deps.reminderRecovery == nil {
			return recoveryFailure(memory.ErrNotSupported)
		}
		queued, reason := 0, proactive.RecoveryInvalid
		err := deps.privacy.WithUser(ctx, userID, func(guarded context.Context) error {
			items, err := deps.reminders.AllForUser(guarded, userID)
			if err != nil {
				return err
			}
			for _, reminder := range items {
				if reminder.ID != reminderID {
					continue
				}
				reason = proactive.RecoveryEligibility(reminder, time.Now().UTC())
				if reason == proactive.RecoveryEligible {
					queued = deps.reminderRecovery.Request(userID, reminderID)
				}
				return nil
			}
			return memory.ErrNotFound
		})
		if err != nil {
			return recoveryFailure(err)
		}
		if reason != proactive.RecoveryEligible {
			return operatorwrite.JSONResponse(http.StatusConflict, map[string]any{"reasonCode": reason})
		}
		status := "offline_pending"
		if queued > 0 {
			status = "scheduled"
		}
		return operatorwrite.JSONResponse(http.StatusAccepted, map[string]any{"status": status, "queuedConnections": queued})
	})
}

func (deps consoleAPI) handleRecoverFactOutbox(w http.ResponseWriter, r *http.Request) {
	operator, ok := operatorClaims(deps.authz, w, r)
	if !ok {
		return
	}
	matchID := r.PathValue("matchId")
	var request struct {
		Limit int `json:"limit"`
	}
	body, err := decodeOperatorJSON(w, r, &request)
	if err != nil || request.Limit < 0 || request.Limit > 100 {
		http.Error(w, "limit must be between 0 and 100", http.StatusBadRequest)
		return
	}
	deps.executeRecoveryWrite(w, r, "recovery:fact_outbox:"+operatorName(operator), "recovery.fact_outbox.retry", body, func(ctx context.Context) (operatorwrite.Response, error) {
		store, supported := deps.matches.(factOutboxRecovery)
		if !supported {
			return recoveryFailure(memory.ErrNotSupported)
		}
		result, err := store.RecoverFactOutbox(ctx, matchID, request.Limit)
		if err != nil {
			return recoveryFailure(err)
		}
		return operatorwrite.JSONResponse(http.StatusAccepted, result)
	})
}

func (deps consoleAPI) handleRecoverSource(w http.ResponseWriter, r *http.Request) {
	operator, ok := operatorClaims(deps.authz, w, r)
	if !ok {
		return
	}
	matchID := r.PathValue("matchId")
	var request datasource.SourceConfig
	body, err := decodeOperatorJSON(w, r, &request)
	if err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	deps.executeRecoveryWrite(w, r, "recovery:source:"+operatorName(operator), "recovery.source.restart", body, func(ctx context.Context) (operatorwrite.Response, error) {
		if deps.sources == nil {
			return recoveryFailure(memory.ErrNotSupported)
		}
		status, err := deps.sources.Start(matchID, request)
		if err != nil {
			return operatorwrite.JSONResponse(http.StatusConflict, map[string]string{"reasonCode": "invalid_source"})
		}
		return operatorwrite.JSONResponse(http.StatusOK, map[string]any{"status": status})
	})
}

func (deps consoleAPI) handleRecoverAutoBroadcast(w http.ResponseWriter, r *http.Request) {
	operator, ok := operatorClaims(deps.authz, w, r)
	if !ok {
		return
	}
	matchID := r.PathValue("matchId")
	deps.executeRecoveryWrite(w, r, "recovery:auto_broadcast:"+operatorName(operator), "recovery.auto_broadcast.resume", []byte("{}"), func(ctx context.Context) (operatorwrite.Response, error) {
		if deps.matches == nil {
			return recoveryFailure(memory.ErrNotSupported)
		}
		policy := deps.matches.Config(matchID).Automation
		policy.Mode = matchstate.AutomationModeActive
		saved, err := deps.matches.SetAutomation(matchID, policy)
		if err != nil {
			return recoveryFailure(err)
		}
		return operatorwrite.JSONResponse(http.StatusOK, map[string]any{"policy": saved})
	})
}
