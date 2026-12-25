-- Keep the match attribution carried by Moment for season-album binding.
-- Existing rows remain unattributed; no match is inferred from their text.
ALTER TABLE embedding_moments ADD COLUMN IF NOT EXISTS match_id TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_embedding_moments_user_match
  ON embedding_moments(user_id, match_id, occurred_at DESC, id DESC);
