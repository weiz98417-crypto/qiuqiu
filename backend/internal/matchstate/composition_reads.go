package matchstate

import (
	"context"
	"encoding/json"
	"sort"
	"time"
)

// ContextEventsRepository reads process records and their authoritative child
// facts from one match revision, including any caller-owned transaction.
type ContextEventsRepository interface {
	ContextEvents(context.Context, string) ([]MatchEvent, error)
}

func (s *Store) ContextEvents(_ context.Context, matchID string) ([]MatchEvent, error) {
	s.mu.RLock()
	events := cloneJSON(s.events[matchID])
	input := FactLedgerProjectInput{MatchID: matchID, Events: events, Config: cloneJSON(s.configs[matchID]), Clock: s.clocks[matchID], Now: s.now()}
	process := publicCompositions(s.compositions[matchID], events)
	observer, enabled := s.projectionAudit, s.projectedReads
	s.mu.RUnlock()
	// Observers may themselves perform a correction; keep callbacks outside the
	// lock while projecting the already captured process and facts together.
	projection := resolvePublicProjection(input, enabled, observer)
	projection.Snapshot.Compositions = process
	return ContextEvents(projection.Snapshot, projection.Events), nil
}

// Process is carried separately from the formal fact ledger. Reading a pass or
// a block must not manufacture a scored goal or a disciplinary decision.
func publicCompositions(state *compositionState, events []MatchEvent) []Composition {
	if state == nil {
		return nil
	}
	var out []Composition
	for _, history := range state.Records {
		if len(history) == 0 {
			continue
		}
		c := history[len(history)-1]
		if c.Status == "published" {
			out = append(out, currentComposition(c, events))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt > out[j].UpdatedAt })
	return out
}

func (s *Store) CompositionHistory(_ context.Context, matchID, id string) ([]Composition, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	state := s.compositions[matchID]
	if state == nil || len(state.Records[id]) == 0 {
		return nil, ErrNotFound
	}
	return cloneJSON(state.Records[id]), nil
}

func (s *PostgresStore) CompositionHistory(ctx context.Context, matchID, id string) ([]Composition, error) {
	rows, err := s.pool.Query(ctx, `SELECT snapshot FROM composition_revisions WHERE match_id=$1 AND composition_id=$2 ORDER BY revision`, matchID, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Composition{}
	for rows.Next() {
		var raw []byte
		var c Composition
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(raw, &c); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, ErrNotFound
	}
	return out, nil
}

func (s *PostgresStore) compositionSnapshot(ctx context.Context, matchID string) (Snapshot, error) {
	projection, err := s.compositionProjection(ctx, matchID)
	return projection.Snapshot, err
}

func (s *PostgresStore) ContextEvents(ctx context.Context, matchID string) ([]MatchEvent, error) {
	projection, err := s.compositionProjection(ctx, matchID)
	if err != nil {
		return nil, err
	}
	return ContextEvents(projection.Snapshot, projection.Events), nil
}

func (s *PostgresStore) compositionProjection(ctx context.Context, matchID string) (resolvedPublicProjection, error) {
	tx, owned, err := s.beginMutation(ctx)
	if err != nil {
		return resolvedPublicProjection{}, err
	}
	defer rollbackOwnedMutation(ctx, tx, owned)
	if err := lockMatchMutation(ctx, tx, matchID); err != nil {
		return resolvedPublicProjection{}, err
	}
	events, err := s.eventsInTransaction(ctx, tx, matchID, true)
	if err != nil {
		return resolvedPublicProjection{}, err
	}
	state, err := s.readCompositionState(ctx, tx, matchID)
	if err != nil {
		return resolvedPublicProjection{}, err
	}
	clock, err := readMatchClock(ctx, tx, matchID)
	if err != nil {
		return resolvedPublicProjection{}, err
	}
	config, err := readMatchConfig(ctx, tx, matchID)
	if err != nil {
		return resolvedPublicProjection{}, err
	}
	s.mu.RLock()
	observer, enabled := s.projectionAudit, s.projectedReads
	s.mu.RUnlock()
	projection := resolvePublicProjection(FactLedgerProjectInput{MatchID: matchID, Events: events, Config: config, Clock: clock, Now: time.Now()}, enabled, observer)
	projection.Snapshot.Compositions = publicCompositions(state, events)
	return projection, nil
}

// ContextEvents returns publication-shaped process records for retrieval only.
// Their child facts retain their own stable ledger identity and are not repeated.
func ContextEvents(snapshot Snapshot, facts []MatchEvent) []MatchEvent {
	out := []MatchEvent{}
	grouped := map[string]bool{}
	for _, c := range snapshot.Compositions {
		eventSnapshot := snapshot
		latest := ""
		for _, o := range allCompositionOutcomes(c) {
			grouped[o.FactID] = true
			for _, f := range facts {
				if f.FactID == o.FactID && f.UpdatedAt >= latest {
					eventSnapshot.Score = f.Score
					latest = f.UpdatedAt
				}
			}
		}
		p := &CompositionPublication{ID: "process:" + c.ID, CompositionID: c.ID, CompositionRevision: c.Revision, MatchID: c.MatchID, Kind: "context", ResponseMode: "facts_only", Composition: c}
		ev := publicationEvent(CompositionResult{Composition: c, Snapshot: eventSnapshot, Publication: p})
		ev.FactID = ""
		out = append(out, ev)
	}
	for _, f := range ActiveEvents(facts) {
		if !grouped[f.FactID] {
			out = append(out, f)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].UpdatedAt > out[j].UpdatedAt })
	return out
}
