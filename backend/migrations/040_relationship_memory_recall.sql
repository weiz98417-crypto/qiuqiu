CREATE TABLE IF NOT EXISTS relationship_memory_index (
  memory_id TEXT PRIMARY KEY,
  user_id TEXT NOT NULL,
  match_id TEXT NOT NULL DEFAULT '',
  kind TEXT NOT NULL,
  content_hash TEXT NOT NULL,
  search_text TEXT NOT NULL DEFAULT '',
  search_tokens TEXT[] NOT NULL DEFAULT '{}',
  embedding vector,
  embedding_model TEXT NOT NULL DEFAULT '',
  embedding_dimensions INT NOT NULL DEFAULT 0,
  indexed_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_relationship_memory_index_user
  ON relationship_memory_index(user_id);

CREATE INDEX IF NOT EXISTS idx_relationship_memory_index_user_kind
  ON relationship_memory_index(user_id, kind);

CREATE INDEX IF NOT EXISTS idx_relationship_memory_index_user_model
  ON relationship_memory_index(user_id, embedding_model);

ALTER TABLE agent_traces
  ADD COLUMN IF NOT EXISTS memory_recall JSONB;
