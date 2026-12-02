-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout='8s';
SET LOCAL statement_timeout='45s';
-- NULL сохраняет политику для запусков без явного выбора. Пустой массив запрещает внешние уведомления.
ALTER TABLE control_plane.runs ADD COLUMN notification_channels jsonb
 CHECK (notification_channels IS NULL OR (jsonb_typeof(notification_channels) = 'array'
  AND jsonb_array_length(notification_channels) <= 8 AND octet_length(notification_channels::text) <= 4096));

-- +goose StatementBegin
CREATE FUNCTION control_plane.guard_run_notification_channels() RETURNS trigger
LANGUAGE plpgsql SET search_path=pg_catalog AS $guard$
BEGIN
 IF OLD.notification_channels IS DISTINCT FROM NEW.notification_channels THEN
  RAISE EXCEPTION 'Run notification choice is immutable' USING ERRCODE='23514';
 END IF;
 RETURN NEW;
END $guard$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION control_plane.guard_run_notification_channels() FROM PUBLIC;
CREATE TRIGGER run_notification_channels_immutable BEFORE UPDATE OF notification_channels ON control_plane.runs
 FOR EACH ROW EXECUTE FUNCTION control_plane.guard_run_notification_channels();
RESET ROLE;
