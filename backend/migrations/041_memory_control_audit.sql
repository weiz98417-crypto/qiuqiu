ALTER TABLE interaction_ledger
  ADD COLUMN IF NOT EXISTS memory_action TEXT,
  ADD COLUMN IF NOT EXISTS memory_kind TEXT,
  ADD COLUMN IF NOT EXISTS memory_count INT NOT NULL DEFAULT 0;

CREATE INDEX IF NOT EXISTS idx_interaction_ledger_memory_control
  ON interaction_ledger(match_id, created_at)
  WHERE kind = 'memory_control';
