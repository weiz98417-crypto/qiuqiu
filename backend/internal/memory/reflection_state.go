package memory

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"
)

var ErrReflectionClaimLost = errors.New("memory: reflection claim lost")

type ReflectionTask struct {
	ID             string          `json:"id"`
	UserID         string          `json:"userId"`
	MatchID        string          `json:"matchId"`
	Trigger        string          `json:"trigger"`
	Moments        []Moment        `json:"moments"`
	MaterialIDs    []string        `json:"materialIds"`
	LeaseUntil     time.Time       `json:"leaseUntil"`
	Lease          int64           `json:"lease"`
	Attempts       int             `json:"attempts"`
	NextAttempt    time.Time       `json:"nextAttempt"`
	Status         string          `json:"status"`
	ReasonCode     string          `json:"reasonCode"`
	Steps          map[string]bool `json:"steps"`
	ReviewRejected bool            `json:"reviewRejected"`
}

type ReflectionResult struct {
	TaskID  string
	UserID  string
	MatchID string
	Trigger string
	Status  string
}

type ReflectionStore interface {
	AddReflectionMoment(context.Context, Moment) error
	ReflectionUsers(context.Context) ([]string, error)
	EndReflectionMatch(context.Context, string, time.Time) error
	ClaimReflection(context.Context, string, string, string, time.Time) (ReflectionTask, bool, error)
	FinishReflection(context.Context, ReflectionTask, ReflectionAudit) error
	RetryReflection(context.Context, ReflectionTask, string, time.Time) error
	CheckpointReflection(context.Context, ReflectionTask, string, bool) error
	ForgetReflectionUser(context.Context, string) error
}

type reflectionUserState struct {
	Materials       map[string]Moment    `json:"materials"`
	Consumed        map[string]bool      `json:"consumed"`
	MaterialTimes   map[string]time.Time `json:"materialTimes"`
	Matches         map[string]time.Time `json:"matches"`
	FinishedMatches map[string]bool      `json:"finishedMatches"`
	Task            *ReflectionTask      `json:"task,omitempty"`
	NextIdle        time.Time            `json:"nextIdle"`
	IdleRounds      int                  `json:"idleRounds"`
}

func newReflectionUserState() reflectionUserState {
	return reflectionUserState{Materials: map[string]Moment{}, Consumed: map[string]bool{}, MaterialTimes: map[string]time.Time{}, Matches: map[string]time.Time{}, FinishedMatches: map[string]bool{}}
}

func reflectionMaterialID(moment Moment) string {
	if moment.ID != "" {
		return moment.ID
	}
	content := fmt.Sprintf("%s\x00%s\x00%s\x00%s\x00%d\x00%s", moment.UserID, moment.Kind, moment.Content, moment.MatchID, moment.LedgerSequence, moment.OccurredAt.UTC().Format(time.RFC3339Nano))
	digest := sha256.Sum256([]byte(content))
	return hex.EncodeToString(digest[:])
}

func (state *reflectionUserState) add(moment Moment) {
	if state.MaterialTimes == nil {
		state.MaterialTimes = map[string]time.Time{}
	}
	materialID := reflectionMaterialID(moment)
	if state.Consumed[materialID] {
		return
	}
	state.Materials[materialID] = moment
	state.MaterialTimes[materialID] = moment.OccurredAt
	if moment.MatchID != "" {
		if moment.OccurredAt.After(state.Matches[moment.MatchID]) {
			state.Matches[moment.MatchID] = moment.OccurredAt
		}
	}
	if state.NextIdle.IsZero() {
		state.NextIdle = moment.OccurredAt.Add(15 * time.Minute)
	}
}

func (state *reflectionUserState) claim(userID, matchID, trigger string, now time.Time, ended map[string]time.Time) (ReflectionTask, bool) {
	state.prune(now)
	if state.Task != nil {
		if state.Task.LeaseUntil.After(now) || state.Task.NextAttempt.After(now) {
			return ReflectionTask{}, false
		}
		state.Task.Lease++
		state.Task.Attempts++
		state.Task.LeaseUntil = now.Add(35 * time.Second)
		return cloneReflectionTask(*state.Task), true
	}
	if trigger == "" {
		var latest time.Time
		for watched, occurred := range state.Matches {
			if _, exists := ended[watched]; exists && !state.FinishedMatches[watched] && (matchID == "" || occurred.After(latest)) {
				matchID, latest = watched, occurred
			}
		}
		if matchID != "" {
			trigger = "post_match"
		} else {
			if len(state.Materials) == 0 || state.NextIdle.After(now) {
				return ReflectionTask{}, false
			}
			state.NextIdle = now.Add(15 * time.Minute)
			state.IdleRounds++
			importance := 0.0
			for _, moment := range state.Materials {
				importance += moment.Importance
			}
			if importance < ReflectImportanceThreshold && state.IdleRounds%5 != 0 {
				return ReflectionTask{}, false
			}
			trigger = "idle"
		}
	}
	if len(state.Materials) == 0 && trigger != "post_match" {
		return ReflectionTask{}, false
	}
	if trigger == "post_match" && state.FinishedMatches[matchID] {
		return ReflectionTask{}, false
	}
	materialIDs := make([]string, 0, len(state.Materials))
	for materialID, moment := range state.Materials {
		if trigger != "post_match" || moment.MatchID == matchID {
			materialIDs = append(materialIDs, materialID)
		}
	}
	sort.Strings(materialIDs)
	moments := make([]Moment, 0, len(materialIDs))
	for _, materialID := range materialIDs {
		moments = append(moments, state.Materials[materialID])
	}
	digest := sha256.Sum256([]byte(fmt.Sprintf("%s|%s|%s|%v", userID, matchID, trigger, materialIDs)))
	task := ReflectionTask{ID: hex.EncodeToString(digest[:]), UserID: userID, MatchID: matchID, Trigger: trigger, Moments: moments, MaterialIDs: materialIDs, Lease: 1, Attempts: 1, LeaseUntil: now.Add(35 * time.Second), Status: "pending", Steps: map[string]bool{}}
	state.Task = &task
	return cloneReflectionTask(task), true
}

func (state *reflectionUserState) prune(now time.Time) {
	if state.MaterialTimes == nil {
		state.MaterialTimes = map[string]time.Time{}
	}
	cutoff := now.Add(-30 * 24 * time.Hour)
	claimed := map[string]bool{}
	if state.Task != nil {
		for _, materialID := range state.Task.MaterialIDs {
			claimed[materialID] = true
		}
	}
	for materialID, moment := range state.Materials {
		if moment.OccurredAt.Before(cutoff) && !claimed[materialID] {
			delete(state.Materials, materialID)
			delete(state.MaterialTimes, materialID)
		}
	}
	for materialID := range state.Consumed {
		occurred, exists := state.MaterialTimes[materialID]
		if !exists {
			state.MaterialTimes[materialID] = now
			continue
		}
		if occurred.Before(cutoff) && !claimed[materialID] {
			delete(state.Consumed, materialID)
			delete(state.MaterialTimes, materialID)
		}
	}
	for matchID, occurred := range state.Matches {
		if occurred.Before(cutoff) && (state.Task == nil || state.Task.MatchID != matchID) {
			delete(state.Matches, matchID)
			delete(state.FinishedMatches, matchID)
		}
	}
}

func cloneReflectionTask(task ReflectionTask) ReflectionTask {
	task.Moments = append([]Moment(nil), task.Moments...)
	task.MaterialIDs = append([]string(nil), task.MaterialIDs...)
	steps := make(map[string]bool, len(task.Steps))
	for step, completed := range task.Steps {
		steps[step] = completed
	}
	task.Steps = steps
	return task
}

func (state *reflectionUserState) finish(task ReflectionTask) error {
	if state.Task == nil || state.Task.ID != task.ID || state.Task.Lease != task.Lease {
		return ErrReflectionClaimLost
	}
	for _, materialID := range task.MaterialIDs {
		delete(state.Materials, materialID)
		state.Consumed[materialID] = true
	}
	if task.Trigger == "post_match" {
		state.FinishedMatches[task.MatchID] = true
	}
	state.Task = nil
	return nil
}

func (state *reflectionUserState) retry(task ReflectionTask, reasonCode string, next time.Time) error {
	if state.Task == nil || state.Task.ID != task.ID || state.Task.Lease != task.Lease {
		return ErrReflectionClaimLost
	}
	state.Task.LeaseUntil = time.Time{}
	state.Task.NextAttempt = next
	state.Task.ReasonCode = reasonCode
	return nil
}

func (state *reflectionUserState) checkpoint(task ReflectionTask, step string, rejected bool) error {
	if state.Task == nil || state.Task.ID != task.ID || state.Task.Lease != task.Lease {
		return ErrReflectionClaimLost
	}
	if state.Task.Steps == nil {
		state.Task.Steps = map[string]bool{}
	}
	state.Task.Steps[step] = true
	state.Task.ReviewRejected = state.Task.ReviewRejected || rejected
	return nil
}

type MemoryReflectionStore struct {
	mu     sync.Mutex
	users  map[string]reflectionUserState
	ended  map[string]time.Time
	audits map[string]ReflectionAudit
}

func NewMemoryReflectionStore() *MemoryReflectionStore {
	return &MemoryReflectionStore{users: map[string]reflectionUserState{}, ended: map[string]time.Time{}, audits: map[string]ReflectionAudit{}}
}

func (store *MemoryReflectionStore) AddReflectionMoment(_ context.Context, moment Moment) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	state, exists := store.users[moment.UserID]
	if !exists {
		state = newReflectionUserState()
	}
	state.add(moment)
	store.users[moment.UserID] = state
	return nil
}

func (store *MemoryReflectionStore) ReflectionUsers(_ context.Context) ([]string, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	users := make([]string, 0, len(store.users))
	for userID := range store.users {
		users = append(users, userID)
	}
	sort.Strings(users)
	return users, nil
}

func (store *MemoryReflectionStore) EndReflectionMatch(_ context.Context, matchID string, now time.Time) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	store.ended[matchID] = now
	return nil
}

func (store *MemoryReflectionStore) ClaimReflection(_ context.Context, userID, matchID, trigger string, now time.Time) (ReflectionTask, bool, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	state, exists := store.users[userID]
	if !exists {
		state = newReflectionUserState()
	}
	task, claimed := state.claim(userID, matchID, trigger, now, store.ended)
	store.users[userID] = state
	return task, claimed, nil
}

func (store *MemoryReflectionStore) FinishReflection(_ context.Context, task ReflectionTask, audit ReflectionAudit) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	state := store.users[task.UserID]
	if _, exists := store.audits[task.ID]; exists && state.Task == nil {
		return nil
	}
	if err := state.finish(task); err != nil {
		return err
	}
	store.audits[task.ID] = audit
	store.users[task.UserID] = state
	return nil
}

func (store *MemoryReflectionStore) RetryReflection(_ context.Context, task ReflectionTask, reasonCode string, next time.Time) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	state := store.users[task.UserID]
	if err := state.retry(task, reasonCode, next); err != nil {
		return err
	}
	store.users[task.UserID] = state
	return nil
}

func (store *MemoryReflectionStore) CheckpointReflection(_ context.Context, task ReflectionTask, step string, rejected bool) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	state := store.users[task.UserID]
	if err := state.checkpoint(task, step, rejected); err != nil {
		return err
	}
	store.users[task.UserID] = state
	return nil
}

func (store *MemoryReflectionStore) ForgetReflectionUser(_ context.Context, userID string) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	delete(store.users, userID)
	for taskID, audit := range store.audits {
		if audit.UserID == userID {
			delete(store.audits, taskID)
		}
	}
	return nil
}

func (store *MemoryReflectionStore) ReflectionAudits(_ context.Context, userID string) ([]ReflectionAudit, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	audits := []ReflectionAudit{}
	for _, audit := range store.audits {
		if audit.UserID == userID {
			audits = append(audits, audit)
		}
	}
	return audits, nil
}
