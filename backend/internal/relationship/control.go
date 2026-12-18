package relationship

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

var ErrMemoryNotFound = errors.New("relationship memory not found")

// MemoryDeletion describes the outcome of a hard memory deletion or clear-all.
type MemoryDeletion struct {
	Deleted       bool
	DeletedIDs    []string
	MemoryKind    string
	MatchID       string
	DeletedCount  int
	IndexDegraded bool
	IndexError    string
}

// ListMemories returns the user's active, unexpired relationship memories in a
// stable category order.
func (d *Director) ListMemories(ctx context.Context, userID string) ([]RelationshipMemory, time.Time, error) {
	if d == nil || d.repository == nil {
		return nil, time.Time{}, errors.New("relationship director is not configured")
	}
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return nil, time.Time{}, errors.New("user id is required")
	}
	now := d.nowTime()
	state, err := d.repository.Load(ctx, userID, "")
	if err != nil {
		return nil, time.Time{}, err
	}
	memories := make([]RelationshipMemory, 0, len(state.Memories))
	for _, memory := range state.Memories {
		if memory.UserID != "" && memory.UserID != userID {
			continue
		}
		if memory.Status != "active" {
			continue
		}
		if memory.ExpiresAt != nil && !memory.ExpiresAt.After(now) {
			continue
		}
		memories = append(memories, cloneRelationshipMemory(memory))
	}
	order := memoryKindOrder()
	sort.SliceStable(memories, func(left, right int) bool {
		leftOrder, leftOK := order[memories[left].Kind]
		rightOrder, rightOK := order[memories[right].Kind]
		if !leftOK {
			leftOrder = len(order)
		}
		if !rightOK {
			rightOrder = len(order)
		}
		if leftOrder != rightOrder {
			return leftOrder < rightOrder
		}
		if !memories[left].CreatedAt.Equal(memories[right].CreatedAt) {
			return memories[left].CreatedAt.After(memories[right].CreatedAt)
		}
		return memories[left].ID < memories[right].ID
	})
	updatedAt := state.Relationship.UpdatedAt
	if updatedAt.IsZero() {
		updatedAt = now
	}
	return memories, updatedAt, nil
}

// DeleteMemory hard-removes one memory and its derived boundary/procedure rules
// through the same CAS retry loop used by normal relationship turns.
func (d *Director) DeleteMemory(ctx context.Context, userID, memoryID string, now time.Time) (MemoryDeletion, error) {
	if d == nil || d.repository == nil {
		return MemoryDeletion{}, errors.New("relationship director is not configured")
	}
	userID = strings.TrimSpace(userID)
	memoryID = strings.TrimSpace(memoryID)
	if userID == "" || memoryID == "" {
		return MemoryDeletion{}, ErrMemoryNotFound
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	probe, err := d.repository.Load(ctx, userID, "")
	if err != nil {
		return MemoryDeletion{}, err
	}
	matchID := ""
	found := false
	for _, memory := range probe.Memories {
		if memory.ID == memoryID && (memory.UserID == "" || memory.UserID == userID) {
			matchID = memory.MatchID
			found = true
			break
		}
	}
	if !found {
		return MemoryDeletion{}, ErrMemoryNotFound
	}
	return d.mutateMemories(ctx, userID, matchID, now, "delete", memoryID, func(state *StateBundle) (MemoryDeletion, bool, error) {
		return deleteMemoryFromState(state, userID, memoryID, matchID)
	})
}

// ClearMemories hard-removes every relationship memory for the user while
// preserving relationship stage, talkativeness/preferences and match facts.
func (d *Director) ClearMemories(ctx context.Context, userID string, now time.Time) (MemoryDeletion, error) {
	if d == nil || d.repository == nil {
		return MemoryDeletion{}, errors.New("relationship director is not configured")
	}
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return MemoryDeletion{}, errors.New("user id is required")
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	return d.mutateMemories(ctx, userID, "", now, "clear", "", func(state *StateBundle) (MemoryDeletion, bool, error) {
		return clearMemoriesFromState(state)
	})
}

func (d *Director) mutateMemories(ctx context.Context, userID, matchID string, now time.Time, action, memoryID string, mutate func(*StateBundle) (MemoryDeletion, bool, error)) (MemoryDeletion, error) {
	for attempt := 0; attempt < 3; attempt++ {
		state, err := d.repository.Load(ctx, userID, matchID)
		if err != nil {
			return MemoryDeletion{}, err
		}
		normalizeStateBundle(&state, userID, matchID)
		result, noop, err := mutate(&state)
		if err != nil {
			return MemoryDeletion{}, err
		}
		if noop {
			d.syncMemoryIndex(ctx, userID, state.Memories, now, &result)
			return result, nil
		}
		state.Relationship.Version++
		state.Match.Version++
		state.Relationship.UpdatedAt = now
		state.Match.UpdatedAt = now
		signalID := fmt.Sprintf("memory-control:%s:%s:%d:%d", userID, action, now.UnixNano(), attempt)
		decision := Decision{
			ID:           "decision:" + signalID,
			SignalID:     signalID,
			StateVersion: state.Match.Version,
			Actions:      []CommunicationAct{ActAcknowledge},
			Relationship: RelationshipView{
				Stage:             state.Relationship.Stage,
				RepairActive:      state.Relationship.Repair.Active,
				RepairCategory:    state.Relationship.Repair.Category,
				BoundaryCount:     len(state.Relationship.Boundaries),
				Talkativeness:     NormalizeTalkativeness(state.Relationship.Preferences.Talkativeness),
				AnalysisAppetite:  state.Relationship.Preferences.AnalysisAppetite,
				InitiativeMode:    state.Relationship.Preferences.InitiativeMode,
				GreetingDelivered: state.Relationship.GreetingDeliveredAt != nil,
			},
			Presentation: PresentationPlan{},
			ReasonCodes:  []string{"memory_control_" + action},
			CreatedAt:    now,
		}
		err = d.repository.CompareAndSwap(ctx, ExpectedVersions{
			Relationship: state.Relationship.Version - 1,
			Match:        state.Match.Version - 1,
		}, StateUpdate{Relationship: state.Relationship, Match: state.Match, Memories: state.Memories, DeletedMemoryIDs: result.DeletedIDs, Decision: decision})
		if errors.Is(err, ErrConcurrentUpdate) {
			continue
		}
		if err != nil {
			return MemoryDeletion{}, err
		}
		d.syncMemoryIndex(ctx, userID, state.Memories, now, &result)
		return result, nil
	}
	return MemoryDeletion{}, ErrConcurrentUpdate
}

func (d *Director) syncMemoryIndex(ctx context.Context, userID string, memories []RelationshipMemory, now time.Time, result *MemoryDeletion) {
	if d == nil || d.indexSync == nil {
		return
	}
	syncResult := d.indexSync.SyncUser(ctx, userID, MemoryIndexDocs(memories, now))
	if len(syncResult.Errors) > 0 {
		result.IndexDegraded = true
		result.IndexError = syncResult.Errors[0]
	}
}

func deleteMemoryFromState(state *StateBundle, userID, memoryID, matchID string) (MemoryDeletion, bool, error) {
	targetIndex := -1
	for index := range state.Memories {
		memory := state.Memories[index]
		if memory.ID != memoryID {
			continue
		}
		if memory.UserID != "" && memory.UserID != userID {
			continue
		}
		targetIndex = index
		break
	}
	if targetIndex < 0 {
		return MemoryDeletion{}, false, ErrMemoryNotFound
	}
	target := state.Memories[targetIndex]
	result := MemoryDeletion{
		Deleted:      true,
		DeletedIDs:   []string{target.ID},
		MemoryKind:   target.Kind,
		MatchID:      matchID,
		DeletedCount: 1,
	}
	removeIDs := map[string]bool{target.ID: true}
	removedTexts := make([]string, 0, 2)
	switch target.Kind {
	case MemoryKindTasteEvidence:
		var payload TasteMemoryPayload
		if json.Unmarshal(target.Payload, &payload) == nil {
			subject := strings.TrimSpace(payload.Subject)
			if subject != "" {
				removedTexts = append(removedTexts, subject)
				state.Relationship.Taste.StylePreferences = removeTastePreference(state.Relationship.Taste.StylePreferences, subject)
				state.Relationship.Taste.PlayerArchetypes = removeTastePreference(state.Relationship.Taste.PlayerArchetypes, subject)
			}
		}
	case MemoryKindOpenThread:
		var payload OpenThreadMemoryPayload
		if json.Unmarshal(target.Payload, &payload) == nil && strings.TrimSpace(payload.Topic) != "" {
			removedTexts = append(removedTexts, strings.TrimSpace(payload.Topic))
		}
	case MemoryKindBoundary:
		var payload BoundaryMemoryPayload
		if json.Unmarshal(target.Payload, &payload) == nil {
			boundaries := make([]UserBoundary, 0, len(state.Relationship.Boundaries))
			matched := false
			for _, boundary := range state.Relationship.Boundaries {
				boundaryID := boundary.ID
				if boundaryID == "" {
					boundaryID = relationshipMemoryID(userID, MemoryKindBoundary, boundary.Scope+"="+boundary.Rule)
				}
				if (boundary.Scope == payload.Scope && boundary.Rule == payload.Rule) || boundaryID == memoryID {
					matched = true
					continue
				}
				boundaries = append(boundaries, boundary)
			}
			state.Relationship.Boundaries = boundaries
			if matched {
				if payload.Scope == "profanity" && payload.Rule == "disabled" {
					state.Relationship.Preferences.ProfanityEnabled = true
				}
				repairCategory := repairCategoryForBoundary(payload.Scope)
				if repairCategory != "" && state.Relationship.Repair.Active && state.Relationship.Repair.Category == repairCategory {
					state.Relationship.Repair = RepairState{}
					for _, memory := range state.Memories {
						if memory.Kind != MemoryKindProcedure {
							continue
						}
						var procedure ProcedureMemoryPayload
						if json.Unmarshal(memory.Payload, &procedure) == nil && procedure.Category == repairCategory {
							removeIDs[memory.ID] = true
						}
					}
				}
			}
		}
	case MemoryKindProcedure:
		var payload ProcedureMemoryPayload
		if json.Unmarshal(target.Payload, &payload) == nil {
			if state.Relationship.Repair.Active && state.Relationship.Repair.Category == payload.Category {
				state.Relationship.Repair = RepairState{}
			}
		}
	}
	kept := make([]RelationshipMemory, 0, len(state.Memories))
	deletedIDs := make([]string, 0, len(removeIDs))
	seenDeleted := make(map[string]bool, len(removeIDs))
	for _, memory := range state.Memories {
		if removeIDs[memory.ID] {
			if !seenDeleted[memory.ID] {
				seenDeleted[memory.ID] = true
				deletedIDs = append(deletedIDs, memory.ID)
			}
			continue
		}
		if memory.Kind == MemoryKindMatchEpisode && len(removedTexts) > 0 {
			memory = scrubEpisodeUserMoments(memory, removedTexts)
		}
		kept = append(kept, memory)
	}
	state.Memories = kept
	result.DeletedIDs = deletedIDs
	result.DeletedCount = len(deletedIDs)
	return result, false, nil
}

func clearMemoriesFromState(state *StateBundle) (MemoryDeletion, bool, error) {
	result := MemoryDeletion{Deleted: true}
	deletedIDs := make([]string, 0, len(state.Memories))
	for _, memory := range state.Memories {
		deletedIDs = append(deletedIDs, memory.ID)
		if result.MatchID == "" && strings.TrimSpace(memory.MatchID) != "" {
			result.MatchID = memory.MatchID
		}
	}
	hasRules := len(state.Relationship.Boundaries) > 0 || state.Relationship.Repair.Active ||
		len(state.Relationship.Taste.StylePreferences) > 0 || len(state.Relationship.Taste.PlayerArchetypes) > 0
	result.DeletedIDs = deletedIDs
	result.DeletedCount = len(deletedIDs)
	if len(deletedIDs) == 0 && !hasRules {
		return result, true, nil
	}
	state.Memories = nil
	state.Relationship.Boundaries = nil
	state.Relationship.Repair = RepairState{}
	state.Relationship.Taste = TasteState{}
	state.Relationship.Preferences.ProfanityEnabled = true
	return result, false, nil
}

func repairCategoryForBoundary(scope string) string {
	if strings.HasPrefix(scope, "banter:") {
		return "banter_boundary"
	}
	return ""
}

func removeTastePreference(preferences []TastePreference, subject string) []TastePreference {
	kept := preferences[:0]
	for _, preference := range preferences {
		if strings.TrimSpace(preference.Subject) == subject {
			continue
		}
		kept = append(kept, preference)
	}
	return kept
}

func scrubEpisodeUserMoments(memory RelationshipMemory, removedTexts []string) RelationshipMemory {
	var payload MatchEpisodePayload
	if json.Unmarshal(memory.Payload, &payload) != nil || len(payload.UserMoments) == 0 {
		return memory
	}
	filtered := make([]string, 0, len(payload.UserMoments))
	changed := false
	for _, moment := range payload.UserMoments {
		drop := false
		for _, removed := range removedTexts {
			if removed != "" && (strings.TrimSpace(moment) == removed || strings.Contains(moment, removed)) {
				drop = true
				break
			}
		}
		if drop {
			changed = true
			continue
		}
		filtered = append(filtered, moment)
	}
	if !changed {
		return memory
	}
	payload.UserMoments = filtered
	payload.Summary = BuildMatchEpisodeSummary(payload.Phase, payload.HomeTeam, payload.AwayTeam, payload.Score, payload.KeyEvents, payload.UserMoments)
	encoded, err := json.Marshal(payload)
	if err != nil {
		return memory
	}
	memory.Payload = encoded
	return memory
}

func memoryKindOrder() map[string]int {
	return map[string]int{
		MemoryKindTasteEvidence: 0,
		MemoryKindOpenThread:    1,
		MemoryKindSharedMoment:  2,
		MemoryKindMatchEpisode:  3,
		MemoryKindBoundary:      4,
		MemoryKindProcedure:     5,
	}
}
