CREATE TABLE IF NOT EXISTS journal_generation_tasks (
  id TEXT PRIMARY KEY,
  user_id TEXT NOT NULL,
  match_id TEXT NOT NULL,
  reflection_status TEXT NOT NULL,
  status TEXT NOT NULL DEFAULT 'pending',
  reason_code TEXT NOT NULL DEFAULT '',
  attempts INT NOT NULL DEFAULT 0,
  lease_id TEXT NOT NULL DEFAULT '',
  lease_until TIMESTAMPTZ,
  next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT now(),
  completed_at TIMESTAMPTZ,
  UNIQUE(user_id,match_id)
);

CREATE TRIGGER user_data_lifecycle BEFORE INSERT OR UPDATE ON journal_generation_tasks
FOR EACH ROW EXECUTE FUNCTION enforce_user_data_lifecycle();
