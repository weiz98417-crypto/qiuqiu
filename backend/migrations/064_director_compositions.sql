-- Process belongs to a composition; formal outcomes remain ledger facts.
ALTER TABLE match_events ADD COLUMN IF NOT EXISTS formal_outcome JSONB;
CREATE TABLE composition_heads (
 match_id TEXT NOT NULL REFERENCES matches(id) ON DELETE CASCADE,
 id TEXT NOT NULL, revision INTEGER NOT NULL CHECK(revision>0),
 status TEXT NOT NULL CHECK(status IN ('published','candidate','revoked')),
 header JSONB NOT NULL, updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 PRIMARY KEY(match_id,id)
);
CREATE TABLE composition_revisions (
 match_id TEXT NOT NULL, composition_id TEXT NOT NULL, revision INTEGER NOT NULL,
 operator_id TEXT NOT NULL, reason TEXT NOT NULL, snapshot JSONB NOT NULL,
 created_at TIMESTAMPTZ NOT NULL DEFAULT now(), PRIMARY KEY(match_id,composition_id,revision),
 FOREIGN KEY(match_id,composition_id) REFERENCES composition_heads(match_id,id) ON DELETE CASCADE
);
CREATE TABLE composition_actions (
 match_id TEXT NOT NULL, composition_id TEXT NOT NULL, id TEXT NOT NULL,
 position INTEGER NOT NULL, kind TEXT NOT NULL, team_id TEXT NOT NULL CHECK(team_id IN ('home','away')),
 details JSONB NOT NULL, PRIMARY KEY(match_id,composition_id,id),
 FOREIGN KEY(match_id,composition_id) REFERENCES composition_heads(match_id,id) ON DELETE CASCADE
);
CREATE TABLE composition_actors (
 match_id TEXT NOT NULL, composition_id TEXT NOT NULL, action_id TEXT NOT NULL, position INTEGER NOT NULL,
 kind TEXT NOT NULL, state TEXT NOT NULL CHECK(state IN ('known','unknown','none','not_applicable')),
 name TEXT NOT NULL, team_id TEXT NOT NULL, PRIMARY KEY(match_id,composition_id,action_id,position),
 FOREIGN KEY(match_id,composition_id,action_id) REFERENCES composition_actions(match_id,composition_id,id) ON DELETE CASCADE
);
CREATE TABLE composition_relations (
 match_id TEXT NOT NULL, composition_id TEXT NOT NULL, action_id TEXT NOT NULL, target_action_id TEXT NOT NULL,
 relation TEXT NOT NULL CHECK(relation IN ('precedes','follows','simultaneous','targets')),
 PRIMARY KEY(match_id,composition_id,action_id),
 FOREIGN KEY(match_id,composition_id,action_id) REFERENCES composition_actions(match_id,composition_id,id) ON DELETE CASCADE,
 FOREIGN KEY(match_id,composition_id,target_action_id) REFERENCES composition_actions(match_id,composition_id,id) ON DELETE CASCADE
);
CREATE TABLE composition_outcome_refs (
 match_id TEXT NOT NULL, composition_id TEXT NOT NULL, outcome_id TEXT NOT NULL, fact_id TEXT NOT NULL,
 fact_revision INTEGER NOT NULL, kind TEXT NOT NULL,
 PRIMARY KEY(match_id,composition_id,outcome_id),
 FOREIGN KEY(match_id,composition_id) REFERENCES composition_heads(match_id,id) ON DELETE CASCADE
);
CREATE TABLE composition_commands (
 match_id TEXT NOT NULL REFERENCES matches(id) ON DELETE CASCADE, command_id TEXT NOT NULL,
 payload_hash TEXT NOT NULL, result JSONB NOT NULL, fact_version BIGINT NOT NULL,
 PRIMARY KEY(match_id,command_id)
);
CREATE TABLE score_calibration_allocations (
 match_id TEXT NOT NULL REFERENCES matches(id) ON DELETE CASCADE,
 goal_fact_id TEXT NOT NULL, calibration_fact_id TEXT NOT NULL,
 team_id TEXT NOT NULL CHECK(team_id IN ('home','away')), PRIMARY KEY(match_id,goal_fact_id)
);
