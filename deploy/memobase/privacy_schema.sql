CREATE TABLE IF NOT EXISTS qiuqiu_privacy_tombstones (
    user_id uuid PRIMARY KEY,
    state text NOT NULL CHECK (state IN ('pending', 'completed')),
    deleted_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS qiuqiu_privacy_operations (
    token uuid PRIMARY KEY,
    user_id uuid NOT NULL,
    owner_id uuid NOT NULL,
    started_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS qiuqiu_privacy_operations_user
    ON qiuqiu_privacy_operations(user_id);

CREATE OR REPLACE FUNCTION qiuqiu_privacy_write_fence() RETURNS trigger AS $$
DECLARE subject uuid; previous_subject uuid;
BEGIN
    IF TG_TABLE_NAME = 'users' THEN subject := NEW.id;
    ELSE subject := NEW.user_id;
    END IF;
    PERFORM pg_advisory_xact_lock_shared(hashtextextended(subject::text, 724617));
    IF TG_OP = 'UPDATE' THEN
        IF TG_TABLE_NAME = 'users' THEN previous_subject := OLD.id;
        ELSE previous_subject := OLD.user_id;
        END IF;
        IF previous_subject <> subject THEN
            PERFORM pg_advisory_xact_lock_shared(hashtextextended(previous_subject::text, 724617));
            IF EXISTS (SELECT 1 FROM qiuqiu_privacy_tombstones WHERE user_id = previous_subject) THEN
                RAISE EXCEPTION 'QIUQIU_PRIVACY_FENCED' USING ERRCODE = '42501';
            END IF;
        END IF;
    END IF;
    IF EXISTS (SELECT 1 FROM qiuqiu_privacy_tombstones WHERE user_id = subject) THEN
        RAISE EXCEPTION 'QIUQIU_PRIVACY_FENCED' USING ERRCODE = '42501';
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

DO $$
DECLARE table_name text;
BEGIN
    FOREACH table_name IN ARRAY ARRAY['users', 'user_profiles', 'general_blobs',
        'buffer_zones', 'user_events', 'user_event_gists', 'user_statuses']
    LOOP
        EXECUTE format('DROP TRIGGER IF EXISTS qiuqiu_privacy_fence ON %I', table_name);
        EXECUTE format('CREATE TRIGGER qiuqiu_privacy_fence BEFORE INSERT OR UPDATE ON %I FOR EACH ROW EXECUTE FUNCTION qiuqiu_privacy_write_fence()', table_name);
    END LOOP;
END;
$$;
