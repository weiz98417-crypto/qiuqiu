CREATE OR REPLACE FUNCTION enforce_user_data_lifecycle() RETURNS TRIGGER AS $$
DECLARE
  lifecycle_status TEXT;
BEGIN
  IF NEW.user_id IS NULL OR NEW.user_id = '' THEN RETURN NEW; END IF;
  IF TG_OP = 'UPDATE' AND OLD.user_id <> NEW.user_id THEN
    RAISE EXCEPTION 'user ownership is immutable' USING ERRCODE = 'P0001';
  END IF;
  PERFORM pg_advisory_xact_lock(hashtextextended('privacy:' || NEW.user_id, 0));
  SELECT status INTO lifecycle_status FROM privacy_tombstones WHERE user_id = NEW.user_id;
  IF lifecycle_status = 'completed' THEN
    RAISE EXCEPTION 'user data has been deleted' USING ERRCODE = 'P0001';
  ELSIF lifecycle_status IS NOT NULL THEN
    RAISE EXCEPTION 'user data deletion is in progress' USING ERRCODE = 'P0001';
  END IF;
  RETURN NEW;
END;
$$ LANGUAGE plpgsql;

DO $$
DECLARE
  private_table RECORD;
BEGIN
  FOR private_table IN SELECT table_name FROM information_schema.columns
    WHERE table_schema = current_schema() AND column_name = 'user_id' AND table_name <> 'privacy_tombstones'
  LOOP
    EXECUTE format('DROP TRIGGER IF EXISTS user_data_lifecycle ON %I', private_table.table_name);
    EXECUTE format('CREATE TRIGGER user_data_lifecycle BEFORE INSERT OR UPDATE ON %I FOR EACH ROW EXECUTE FUNCTION enforce_user_data_lifecycle()', private_table.table_name);
  END LOOP;
END;
$$;
