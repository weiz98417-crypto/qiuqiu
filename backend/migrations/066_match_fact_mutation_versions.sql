-- Status transitions invalidate composition drafts while preserving the
-- original ledger-recording order used for replay and score annotations.
CREATE TABLE match_fact_versions (
    match_id TEXT PRIMARY KEY REFERENCES matches(id) ON DELETE CASCADE,
    version BIGINT NOT NULL CHECK (version >= 0)
);
