ALTER TABLE match_clocks DROP CONSTRAINT IF EXISTS match_clocks_period_check;
ALTER TABLE match_clocks ADD CONSTRAINT match_clocks_period_check CHECK(period IN ('pre_match','first_half','halftime','second_half','extra_time','fulltime','pre_extra_time','extra_time_first_half','extra_time_halftime','extra_time_second_half','pre_shootout','shootout'));
ALTER TABLE match_clocks ADD COLUMN IF NOT EXISTS metadata JSONB NOT NULL DEFAULT '{}';
CREATE TABLE match_clock_operations (
 match_id TEXT NOT NULL REFERENCES matches(id) ON DELETE CASCADE, version BIGINT NOT NULL,
 command_id TEXT, payload_hash TEXT NOT NULL, result JSONB NOT NULL,
 PRIMARY KEY(match_id,version), UNIQUE(match_id,command_id)
);
