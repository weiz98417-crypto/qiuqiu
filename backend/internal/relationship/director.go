package relationship

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

type CompanionDirector interface {
	Apply(ctx context.Context, signal Signal) (Decision, error)
}

type Director struct {
	repository   StateRepository
	recallConfig RecallConfig
	recallIndex  MemoryRecallIndex
	indexSync    MemoryIndexSync
	episodeTTL   time.Duration
	now          func() time.Time
}

func NewDirector(repository StateRepository) *Director {
	return &Director{
		repository:   repository,
		recallConfig: DefaultRecallConfig(),
		episodeTTL:   90 * 24 * time.Hour,
		now:          time.Now,
	}
}

func (d *Director) WithNow(now func() time.Time) *Director {
	if d != nil && now != nil {
		d.now = now
	}
	return d
}

func (d *Director) nowTime() time.Time {
	if d != nil && d.now != nil {
		return d.now().UTC()
	}
	return time.Now().UTC()
}

func (d *Director) WithRecallConfig(cfg RecallConfig) *Director {
	if d != nil {
		d.recallConfig = normalizeRecallConfig(cfg)
	}
	return d
}

func (d *Director) WithMemoryRecallIndex(index MemoryRecallIndex) *Director {
	if d != nil {
		d.recallIndex = index
	}
	return d
}

func (d *Director) WithMemoryIndexSync(sync MemoryIndexSync) *Director {
	if d != nil {
		d.indexSync = sync
	}
	return d
}

func (d *Director) WithMatchEpisodeTTL(ttl time.Duration) *Director {
	if d != nil && ttl > 0 {
		d.episodeTTL = ttl
	}
	return d
}

// SetTalkativeness is the director entry point for persisting the user's
// talkativeness preference through the same idempotent signal/CAS path as
// other relationship state updates.
func (d *Director) SetTalkativeness(ctx context.Context, signalID, userID, matchID, action, target string, now time.Time) (Decision, error) {
	signalID = strings.TrimSpace(signalID)
	if signalID == "" {
		signalID = fmt.Sprintf("preferences:%s:%s:%s:%d", strings.TrimSpace(userID), strings.TrimSpace(matchID), strings.TrimSpace(action), now.UnixNano())
	}
	return d.Apply(ctx, Signal{
		ID: signalID, Kind: SignalPreferencesUpdated,
		UserID: strings.TrimSpace(userID), MatchID: strings.TrimSpace(matchID),
		OccurredAt: now, ReceivedAt: time.Now().UTC(),
		Preferences: &PreferencesSignal{Action: strings.TrimSpace(action), Talkativeness: strings.TrimSpace(target)},
	})
}

func (d *Director) Apply(ctx context.Context, signal Signal) (Decision, error) {
	if d == nil || d.repository == nil {
		return Decision{}, errors.New("relationship director is not configured")
	}
	if err := validateSignal(signal); err != nil {
		return Decision{}, err
	}
	if decision, ok, err := d.repository.DecisionBySignal(ctx, signal.UserID, signal.MatchID, signal.ID); err != nil {
		return Decision{}, err
	} else if ok {
		if signal.Kind == SignalMatchEvent && signal.Match != nil && signal.Match.Critical && signal.FactRevision != "" && signal.FactRevision != decision.FactRevision {
			state, loadErr := d.repository.Load(ctx, signal.UserID, signal.MatchID)
			if loadErr != nil {
				return Decision{}, loadErr
			}
			normalizeStateBundle(&state, signal.UserID, signal.MatchID)
			refreshedDecision := cloneDecision(decision)
			if decision.RefreshCount == 0 {
				refreshedDecision.FactRevision = signal.FactRevision
				refreshedDecision.RefreshCount = 1
				refreshedDecision.ReasonCodes = append(refreshedDecision.ReasonCodes, "critical_fact_refreshed")
				refreshedDecision.Speech = speechFor(signal, decision.Actions, state.Relationship, state.Match)
				refreshedDecision.Presentation = PresentationFor(PresentationInput{
					Affect: state.Match.Affect, Stage: state.Relationship.Stage, RepairActive: state.Relationship.Repair.Active,
					BanterApproved: firstAllowedBanterScope(state.Relationship.Banter) != "",
					Actions:        decision.Actions, Signal: signal,
				})
				refreshedDecision.AffectTransition = nil
			}
			refreshed, found, refreshErr := d.repository.RefreshDecision(ctx, signal.UserID, signal.MatchID, signal.ID, refreshedDecision)
			if refreshErr != nil {
				return Decision{}, refreshErr
			}
			if found {
				return refreshed, nil
			}
		}
		return decision, nil
	}

	for attempt := 0; attempt < 3; attempt++ {
		state, err := d.repository.Load(ctx, signal.UserID, signal.MatchID)
		if err != nil {
			return Decision{}, err
		}
		normalizeStateBundle(&state, signal.UserID, signal.MatchID)
		updatedAt := signal.ReceivedAt.UTC()
		if updatedAt.IsZero() {
			updatedAt = signal.OccurredAt.UTC()
		}
		if updatedAt.IsZero() {
			updatedAt = time.Now().UTC()
		}
		actions, reasons, affectTransition := applyPolicyWithAffect(&state, signal, updatedAt)
		reasons = append(reasons, applyRelationshipMemory(&state, signal, updatedAt, d.episodeTTL)...)
		decisionID := "decision:" + signal.UserID + ":" + signal.MatchID + ":" + signal.ID
		selectedMemories, recallTrace := d.recallMemories(ctx, &state, signal, actions, updatedAt, decisionID, 0)
		if signal.FactRevision != "" {
			state.Match.LastFactRevision = signal.FactRevision
		}
		recordActions(&state.Match, signal.ID, actions, updatedAt)
		advanceStage(&state.Relationship)
		state.Relationship.UpdatedAt = updatedAt
		state.Match.UpdatedAt = updatedAt
		state.Match.LastSignalID = signal.ID
		state.Relationship.Version++
		state.Match.Version++
		decision := Decision{
			ID:           decisionID,
			SignalID:     signal.ID,
			FactRevision: signal.FactRevision,
			StateVersion: state.Match.Version,
			Actions:      actions,
			Relationship: RelationshipView{
				Stage:               state.Relationship.Stage,
				RepairActive:        state.Relationship.Repair.Active,
				RepairCategory:      state.Relationship.Repair.Category,
				BoundaryCount:       len(state.Relationship.Boundaries),
				AllowedBanterScopes: allowedBanterScopes(state.Relationship.Banter),
				GreetingDelivered:   state.Relationship.GreetingDeliveredAt != nil,
				InitiativeMode:      state.Relationship.Preferences.InitiativeMode,
				Talkativeness:       NormalizeTalkativeness(state.Relationship.Preferences.Talkativeness),
				AnalysisAppetite:    state.Relationship.Preferences.AnalysisAppetite,
			},
			Presentation: PresentationFor(PresentationInput{
				Affect: state.Match.Affect, Stage: state.Relationship.Stage, RepairActive: state.Relationship.Repair.Active,
				BanterApproved: firstAllowedBanterScope(state.Relationship.Banter) != "",
				Actions:        actions, Signal: signal,
			}),
			Speech:        speechFor(signal, actions, state.Relationship, state.Match),
			Memories:         selectedMemories,
			MemoryRecall:     recallTrace,
			AffectTransition: affectTransition,
			PlaybackState:    state.Match.PlaybackState,
			ReasonCodes:   append([]string{"relationship_decision"}, reasons...),
			CreatedAt:     updatedAt,
		}
		err = d.repository.CompareAndSwap(ctx, ExpectedVersions{
			Relationship: state.Relationship.Version - 1,
			Match:        state.Match.Version - 1,
		}, StateUpdate{Relationship: state.Relationship, Match: state.Match, Memories: state.Memories, Decision: decision})
		if err == nil {
			if d.indexSync != nil {
				d.indexSync.SyncUser(ctx, signal.UserID, MemoryIndexDocs(state.Memories, updatedAt))
			}
			return decision, nil
		}
		if !errors.Is(err, ErrConcurrentUpdate) {
			return Decision{}, err
		}
		if decision, ok, lookupErr := d.repository.DecisionBySignal(ctx, signal.UserID, signal.MatchID, signal.ID); lookupErr != nil {
			return Decision{}, lookupErr
		} else if ok {
			return decision, nil
		}
	}
	return Decision{}, ErrConcurrentUpdate
}

func validateSignal(signal Signal) error {
	if strings.TrimSpace(signal.ID) == "" {
		return fmt.Errorf("signal id is required")
	}
	if strings.TrimSpace(signal.UserID) == "" {
		return fmt.Errorf("user id is required")
	}
	if strings.TrimSpace(signal.MatchID) == "" {
		return fmt.Errorf("match id is required")
	}
	switch signal.Kind {
	case SignalSessionOpened, SignalUserTurn, SignalMatchEvent, SignalDeliveryResult:
		return nil
	case SignalPreferencesUpdated:
		if signal.Preferences == nil {
			return fmt.Errorf("preferences payload is required")
		}
		return nil
	default:
		return fmt.Errorf("unsupported signal kind %q", signal.Kind)
	}
}
