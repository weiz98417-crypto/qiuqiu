package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"sync"

	"qiuqiu/internal/companion"
	"qiuqiu/internal/interaction"
	"qiuqiu/internal/matchstate"
	"qiuqiu/internal/memory"
	"qiuqiu/internal/privacy"
)

const reflectionRecoveryPageSize = 128

type reflectionWatch struct {
	userID  string
	matchID string
}

type reflectionRecovery struct {
	mu          sync.Mutex
	ledger      interaction.RecoveryLedger
	repository  matchstate.Repository
	lifecycle   *privacy.Service
	pageSize    int
	cursor      string
	nextCursor  string
	watched     []reflectionWatch
	pagePending bool
}

func reflectionRecoveryOptions(ledger interaction.RecoveryLedger, repository matchstate.Repository, lifecycle *privacy.Service) []memory.QueueOption {
	if ledger == nil || repository == nil || lifecycle == nil {
		return nil
	}
	source := &reflectionRecovery{ledger: ledger, repository: repository, lifecycle: lifecycle, pageSize: reflectionRecoveryPageSize}
	return []memory.QueueOption{memory.WithReflectionSource(source.moments), memory.WithReflectionMatchSource(source.endedMatches), memory.WithReflectionSourceCommit(source.commit)}
}

func (source *reflectionRecovery) moments(ctx context.Context) ([]memory.Moment, error) {
	source.mu.Lock()
	defer source.mu.Unlock()
	page, err := source.ledger.RecoveryEvents(ctx, source.cursor, source.pageSize)
	if err != nil {
		return nil, err
	}
	moments := []memory.Moment{}
	watched := map[reflectionWatch]bool{}
	for _, event := range page.Events {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		err := source.lifecycle.WithUser(ctx, event.UserID, func(guarded context.Context) error {
			if err := guarded.Err(); err != nil {
				return err
			}
			var projected []memory.Moment
			switch event.Source {
			case string(companion.TurnKindUser):
				if !reflectionTurnMatchesTrace(event) {
					return nil
				}
				projected = companion.ReflectionMoments(event)
			case string(companion.TurnKindMatchEvent):
				_, facts, snapshot, err := recoveryProjection(guarded, source.repository, event.MatchID)
				if err != nil {
					return err
				}
				fact, found := source.matchFact(event, facts)
				if !found {
					return nil
				}
				projected = companion.ReflectionMatchMoments(event, fact, snapshot)
			default:
				return nil
			}
			watched[reflectionWatch{userID: event.UserID, matchID: event.MatchID}] = true
			moments = append(moments, projected...)
			return nil
		})
		if err != nil && !reflectionRecoveryDeleted(err) {
			return nil, err
		}
	}
	source.watched = make([]reflectionWatch, 0, len(watched))
	for watch := range watched {
		source.watched = append(source.watched, watch)
	}
	source.nextCursor = page.NextCursor
	source.pagePending = true
	return moments, nil
}

func (source *reflectionRecovery) endedMatches(ctx context.Context) ([]string, error) {
	source.mu.Lock()
	defer source.mu.Unlock()
	if !source.pagePending {
		return nil, nil
	}
	ended := map[string]bool{}
	for _, watch := range source.watched {
		err := source.lifecycle.WithUser(ctx, watch.userID, func(guarded context.Context) error {
			if err := guarded.Err(); err != nil {
				return err
			}
			config, facts, _, err := recoveryProjection(guarded, source.repository, watch.matchID)
			if err != nil {
				return err
			}
			if config.Lifecycle == matchstate.LifecycleFinished {
				ended[watch.matchID] = true
				return nil
			}
			for _, fact := range facts {
				if fact.MatchID == watch.matchID && (fact.EventType == "match_end" || fact.EventType == "fulltime") {
					ended[watch.matchID] = true
					break
				}
			}
			return nil
		})
		if err != nil && !reflectionRecoveryDeleted(err) {
			return nil, err
		}
	}
	matches := make([]string, 0, len(ended))
	for matchID := range ended {
		matches = append(matches, matchID)
	}
	sort.Strings(matches)
	return matches, nil
}

func (source *reflectionRecovery) commit(ctx context.Context) error {
	source.mu.Lock()
	defer source.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if !source.pagePending {
		return nil
	}
	source.cursor = source.nextCursor
	source.watched = nil
	source.pagePending = false
	return nil
}

func (source *reflectionRecovery) matchFact(event interaction.Event, facts []matchstate.MatchEvent) (matchstate.MatchEvent, bool) {
	if event.Kind != interaction.KindTurnPlanned || event.Stale || event.UserID == "" || event.CreatedAt.IsZero() {
		return matchstate.MatchEvent{}, false
	}
	if len(event.TracePayload) > 0 && !reflectionTurnMatchesTrace(event) {
		return matchstate.MatchEvent{}, false
	}
	for _, fact := range facts {
		if fact.MatchID != event.MatchID || fact.ID != event.SignalID || event.FactRevision != fmt.Sprintf("%d:%s", fact.FactRevision, fact.FactStatus) {
			continue
		}
		for _, factID := range event.FactIDs {
			if factID == fact.ID {
				return fact, true
			}
		}
	}
	return matchstate.MatchEvent{}, false
}

func recoveryProjection(ctx context.Context, repository matchstate.Repository, matchID string) (matchstate.MatchConfig, []matchstate.MatchEvent, matchstate.Snapshot, error) {
	if err := ctx.Err(); err != nil {
		return matchstate.MatchConfig{}, nil, matchstate.Snapshot{}, err
	}
	if reader, ok := repository.(interface {
		RecoveryProjection(context.Context, string) (matchstate.MatchConfig, []matchstate.MatchEvent, matchstate.Snapshot, error)
	}); ok {
		return reader.RecoveryProjection(ctx, matchID)
	}
	return repository.Config(matchID), repository.PublicEvents(matchID), repository.PublicSnapshot(matchID), nil
}

func reflectionTurnMatchesTrace(event interaction.Event) bool {
	if event.Kind != interaction.KindTurnPlanned || event.Stale || event.UserID == "" || event.MatchID == "" || len(event.TracePayload) == 0 {
		return false
	}
	var trace companion.Trace
	return json.Unmarshal(event.TracePayload, &trace) == nil && trace.ID == event.TraceID && trace.UserID == event.UserID && trace.MatchID == event.MatchID && !trace.CreatedAt.IsZero()
}

func reflectionRecoveryDeleted(err error) bool {
	return errors.Is(err, privacy.ErrDataDeleted) || errors.Is(err, privacy.ErrDeletionInProgress)
}
