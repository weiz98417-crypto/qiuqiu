ALTER TABLE privacy_tombstones
  ADD COLUMN IF NOT EXISTS phase TEXT NOT NULL DEFAULT 'requested',
  ADD COLUMN IF NOT EXISTS attempts INT NOT NULL DEFAULT 0,
  ADD COLUMN IF NOT EXISTS next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  ADD COLUMN IF NOT EXISTS lease_until TIMESTAMPTZ,
  ADD COLUMN IF NOT EXISTS lease_id TEXT NOT NULL DEFAULT '';

UPDATE privacy_tombstones SET reason = 'user_request', error = '';

CREATE INDEX IF NOT EXISTS privacy_deletion_due
  ON privacy_tombstones(next_attempt_at, lease_until)
  WHERE status IN ('pending', 'failed');
