package matchstate

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

func (s *PostgresStore) readCompositionState(ctx context.Context, q postgresConflictQueryer, matchID string) (*compositionState, error) {
	state := newCompositionState()
	rows, err := q.Query(ctx, `SELECT header FROM composition_heads WHERE match_id=$1 ORDER BY updated_at DESC`, matchID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var b []byte
		var c Composition
		if err = rows.Scan(&b); err != nil {
			rows.Close()
			return nil, err
		}
		if err = json.Unmarshal(b, &c); err != nil {
			rows.Close()
			return nil, err
		}
		state.Records[c.ID] = []Composition{c}
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, err
	}
	for id, h := range state.Records {
		c := h[0]
		if err = s.loadCompositionActions(ctx, q, &c); err != nil {
			return nil, err
		}
		state.Records[id] = []Composition{c}
	}
	err = q.QueryRow(ctx, `SELECT GREATEST(COALESCE((SELECT MAX(fact_version) FROM composition_commands WHERE match_id=$1),0),COALESCE((SELECT version FROM match_fact_versions WHERE match_id=$1),0))`, matchID).Scan(&state.Version)
	return state, err
}
func (s *PostgresStore) Compositions(ctx context.Context, matchID string) ([]Composition, int64, error) {
	tx, owned, err := s.beginMutation(ctx)
	if err != nil {
		return nil, 0, err
	}
	defer rollbackOwnedMutation(ctx, tx, owned)
	if err = lockMatchMutation(ctx, tx, matchID); err != nil {
		return nil, 0, err
	}
	state, err := s.readCompositionState(ctx, tx, matchID)
	if err != nil {
		return nil, 0, err
	}
	events, err := s.eventsInTransaction(ctx, tx, matchID, true)
	if err != nil {
		return nil, 0, err
	}
	out := []Composition{}
	for _, h := range state.Records {
		out = append(out, currentComposition(h[len(h)-1], events))
	}
	return out, compositionVersion(events, state), nil
}
func (s *PostgresStore) Composition(ctx context.Context, matchID, id string) (Composition, error) {
	all, _, err := s.Compositions(ctx, matchID)
	if err != nil {
		return Composition{}, err
	}
	for _, c := range all {
		if c.ID == id {
			return c, nil
		}
	}
	return Composition{}, ErrNotFound
}
func (s *PostgresStore) PreviewComposition(ctx context.Context, matchID string, cmd CompositionCommand) (CompositionResult, error) {
	return s.compose(ctx, matchID, cmd, false)
}
func (s *PostgresStore) PublishComposition(ctx context.Context, matchID string, cmd CompositionCommand) (CompositionResult, error) {
	return s.compose(ctx, matchID, cmd, true)
}
func (s *PostgresStore) compose(ctx context.Context, matchID string, cmd CompositionCommand, commit bool) (CompositionResult, error) {
	tx, owned, err := s.beginMutation(ctx)
	if err != nil {
		return CompositionResult{}, err
	}
	defer rollbackOwnedMutation(ctx, tx, owned)
	if err = lockMatchMutation(ctx, tx, matchID); err != nil {
		return CompositionResult{}, err
	}
	var savedHash string
	var saved []byte
	err = tx.QueryRow(ctx, `SELECT payload_hash,result FROM composition_commands WHERE match_id=$1 AND command_id=$2`, matchID, cmd.CommandID).Scan(&savedHash, &saved)
	if err == nil {
		if savedHash != commandHash(cmd) {
			return CompositionResult{}, ErrConflict
		}
		var r CompositionResult
		if err = json.Unmarshal(saved, &r); err != nil {
			return r, err
		}
		r.Replayed = true
		return r, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return CompositionResult{}, err
	}
	state, err := s.readCompositionState(ctx, tx, matchID)
	if err != nil {
		return CompositionResult{}, err
	}
	events, err := s.eventsInTransaction(ctx, tx, matchID, true)
	if err != nil {
		return CompositionResult{}, err
	}
	clock, err := readMatchClock(ctx, tx, matchID)
	if err != nil {
		return CompositionResult{}, err
	}
	config, err := readMatchConfig(ctx, tx, matchID)
	if err != nil {
		return CompositionResult{}, err
	}
	var old Composition
	if h := state.Records[cmd.Composition.ID]; len(h) > 0 {
		old = currentComposition(h[len(h)-1], events)
	}
	r, next, err := buildComposition(matchID, cmd, old, events, config, clock, compositionVersion(events, state), time.Now())
	if err != nil || !commit {
		return r, err
	}
	if err = ensureMatch(ctx, tx, matchID, config); err != nil {
		return r, err
	}
	known := map[string]MatchEvent{}
	for _, ev := range events {
		known[ev.ID] = ev
	}
	for i := range next {
		ev := &next[i]
		prior, ok := known[ev.ID]
		if ok {
			if prior.Status != ev.Status {
				if _, err = tx.Exec(ctx, `UPDATE match_events SET status=$3,updated_at=now() WHERE match_id=$1 AND id=$2`, matchID, ev.ID, ev.Status); err != nil {
					return r, err
				}
			}
			continue
		}
		if err = insertEvent(ctx, tx, ev); err != nil {
			return r, err
		}
		data, _ := json.Marshal(ev.FormalOutcome)
		if _, err = tx.Exec(ctx, `UPDATE match_events SET formal_outcome=$2 WHERE id=$1`, ev.ID, data); err != nil {
			return r, err
		}
		if err = insertFactRevision(ctx, tx, *ev); err != nil {
			return r, err
		}
		if err = insertParticipants(ctx, tx, ev.ID, ev.Participants); err != nil {
			return r, err
		}
		if ev.FormalOutcome != nil && ev.FormalOutcome.Goal != nil && ev.FormalOutcome.Goal.CalibrationFactID != "" {
			if _, err = tx.Exec(ctx, `INSERT INTO score_calibration_allocations(match_id,goal_fact_id,calibration_fact_id,team_id) VALUES($1,$2,$3,$4) ON CONFLICT(match_id,goal_fact_id) DO NOTHING`, matchID, ev.FactID, ev.FormalOutcome.Goal.CalibrationFactID, ev.TeamID); err != nil {
				return r, err
			}
		}
	}
	// insertEvent assigns ledger sequences under this same match lock.
	r.Snapshot = resolvePublicProjection(FactLedgerProjectInput{MatchID: matchID, Events: next, Config: config, Clock: clock, Now: time.Now()}, true, nil).Snapshot
	r.Publication.Snapshot = r.Snapshot
	if err = persistComposition(ctx, tx, r.Composition, cmd.OperatorID, cmd.Reason); err != nil {
		return r, err
	}
	data, _ := json.Marshal(r)
	if _, err = tx.Exec(ctx, `INSERT INTO composition_commands(match_id,command_id,payload_hash,result,fact_version) VALUES($1,$2,$3,$4,$5)`, matchID, cmd.CommandID, commandHash(cmd), data, r.MatchFactVersion); err != nil {
		return r, err
	}
	if cmd.Mode != "candidate" {
		if err = enqueueMatchEvent(ctx, tx, publicationEvent(r)); err != nil {
			return r, err
		}
	}
	if err = commitOwnedMutation(ctx, tx, owned); err != nil {
		return r, err
	}
	if owned && cmd.Mode != "candidate" {
		s.kickOutbox(publicationEvent(r))
	}
	return r, nil
}
func referenceHeader(c Composition) Composition {
	h := cloneJSON(c)
	h.Actions = nil
	for i, o := range h.Outcomes {
		h.Outcomes[i] = FormalOutcome{ID: o.ID, FactID: o.FactID, FactRevision: o.FactRevision, Kind: o.Kind}
	}
	for i, o := range h.Substitutions {
		h.Substitutions[i] = Substitution{ID: o.ID, FactID: o.FactID, FactRevision: o.FactRevision}
	}
	for i, o := range h.TacticalStates {
		h.TacticalStates[i] = TacticalState{ID: o.ID, FactID: o.FactID, FactRevision: o.FactRevision}
	}
	for i, o := range h.ShootoutKicks {
		h.ShootoutKicks[i] = ShootoutKick{ID: o.ID, FactID: o.FactID, FactRevision: o.FactRevision}
	}
	return h
}
func persistComposition(ctx context.Context, tx pgx.Tx, c Composition, operator, reason string) error {
	header, _ := json.Marshal(referenceHeader(c))
	full, _ := json.Marshal(c)
	if _, err := tx.Exec(ctx, `INSERT INTO composition_heads(match_id,id,revision,status,header) VALUES($1,$2,$3,$4,$5) ON CONFLICT(match_id,id) DO UPDATE SET revision=$3,status=$4,header=$5,updated_at=now()`, c.MatchID, c.ID, c.Revision, c.Status, header); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO composition_revisions(match_id,composition_id,revision,operator_id,reason,snapshot) VALUES($1,$2,$3,$4,$5,$6)`, c.MatchID, c.ID, c.Revision, operator, reason, full); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM composition_actions WHERE match_id=$1 AND composition_id=$2`, c.MatchID, c.ID); err != nil {
		return err
	}
	for i, a := range c.Actions {
		details := a
		details.Actors = nil
		details.TargetActionID = ""
		details.Relation = ""
		data, _ := json.Marshal(details)
		if _, err := tx.Exec(ctx, `INSERT INTO composition_actions(match_id,composition_id,id,position,kind,team_id,details) VALUES($1,$2,$3,$4,$5,$6,$7)`, c.MatchID, c.ID, a.ID, i, a.Kind, a.TeamID, data); err != nil {
			return err
		}
		for j, p := range a.Actors {
			if _, err := tx.Exec(ctx, `INSERT INTO composition_actors(match_id,composition_id,action_id,position,kind,state,name,team_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, c.MatchID, c.ID, a.ID, j, p.Kind, p.State, p.Name, p.TeamID); err != nil {
				return err
			}
		}
	}
	for _, a := range c.Actions {
		if a.TargetActionID != "" {
			if _, err := tx.Exec(ctx, `INSERT INTO composition_relations(match_id,composition_id,action_id,target_action_id,relation) VALUES($1,$2,$3,$4,$5)`, c.MatchID, c.ID, a.ID, a.TargetActionID, a.Relation); err != nil {
				return err
			}
		}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM composition_outcome_refs WHERE match_id=$1 AND composition_id=$2`, c.MatchID, c.ID); err != nil {
		return err
	}
	for _, o := range allCompositionOutcomes(c) {
		if _, err := tx.Exec(ctx, `INSERT INTO composition_outcome_refs(match_id,composition_id,outcome_id,fact_id,fact_revision,kind) VALUES($1,$2,$3,$4,$5,$6)`, c.MatchID, c.ID, o.ID, o.FactID, o.FactRevision, o.Kind); err != nil {
			return err
		}
	}
	return nil
}
func (s *PostgresStore) loadCompositionActions(ctx context.Context, q postgresRowsQueryer, c *Composition) error {
	rows, err := q.Query(ctx, `SELECT details FROM composition_actions WHERE match_id=$1 AND composition_id=$2 ORDER BY position`, c.MatchID, c.ID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var b []byte
		var a FootballAction
		if err = rows.Scan(&b); err != nil {
			rows.Close()
			return err
		}
		if err = json.Unmarshal(b, &a); err != nil {
			rows.Close()
			return err
		}
		c.Actions = append(c.Actions, a)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	for i := range c.Actions {
		a := &c.Actions[i]
		rows, err = q.Query(ctx, `SELECT kind,state,name,team_id FROM composition_actors WHERE match_id=$1 AND composition_id=$2 AND action_id=$3 ORDER BY position`, c.MatchID, c.ID, a.ID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var p Actor
			if err = rows.Scan(&p.Kind, &p.State, &p.Name, &p.TeamID); err != nil {
				rows.Close()
				return err
			}
			a.Actors = append(a.Actors, p)
		}
		rows.Close()
		if err = rows.Err(); err != nil {
			return err
		}
		rows, err = q.Query(ctx, `SELECT target_action_id,relation FROM composition_relations WHERE match_id=$1 AND composition_id=$2 AND action_id=$3`, c.MatchID, c.ID, a.ID)
		if err != nil {
			return err
		}
		for rows.Next() {
			if err = rows.Scan(&a.TargetActionID, &a.Relation); err != nil {
				rows.Close()
				return err
			}
		}
		rows.Close()
		if err = rows.Err(); err != nil {
			return err
		}
	}
	return nil
}
