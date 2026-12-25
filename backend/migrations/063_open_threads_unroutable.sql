-- The intent router records unknown utterances in the same topic ledger.
-- Preserve existing rows while admitting the kind already emitted by memory.
ALTER TABLE open_threads DROP CONSTRAINT IF EXISTS open_threads_kind_check;
ALTER TABLE open_threads ADD CONSTRAINT open_threads_kind_check
  CHECK (kind IN ('unanswered_question', 'promise', 'emotional_moment', 'prediction', 'unroutable'));
