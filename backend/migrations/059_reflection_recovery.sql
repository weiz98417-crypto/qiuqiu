ALTER TABLE memory_reflection_audit
  ADD COLUMN IF NOT EXISTS run_key TEXT NOT NULL DEFAULT '';

UPDATE memory_reflection_audit
SET run_key = user_id || '|' || match_id || '|' || trigger_kind || '|' || id::text
WHERE run_key = '';

CREATE UNIQUE INDEX IF NOT EXISTS uq_memory_reflection_audit_run_key
  ON memory_reflection_audit(run_key)
  WHERE run_key <> '';

CREATE TABLE IF NOT EXISTS memory_reflection_state (
  user_id TEXT PRIMARY KEY,
  state JSONB NOT NULL,
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS memory_reflection_match_ends (
  match_id TEXT PRIMARY KEY,
  ended_at TIMESTAMPTZ NOT NULL
);
