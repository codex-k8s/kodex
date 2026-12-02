-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout='8s';
SET LOCAL statement_timeout='45s';

ALTER TABLE control_plane.ssh_identity_health_probes
 ADD COLUMN target_host text,
 ADD COLUMN target_login text,
 ADD CONSTRAINT ssh_health_target_display CHECK (
  (target_host IS NULL AND target_login IS NULL) OR
  (outcome IS NOT DISTINCT FROM 'AUTHENTICATED' AND target_host IS NOT NULL AND target_login IS NOT NULL
   AND target_host ~ '^[0-9a-f:.]{1,45}$'
   AND target_login ~ '^[a-z_][a-z0-9_-]{0,31}$' AND target_login<>'root')
 );

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION control_plane.guard_ssh_health_receipt() RETURNS trigger LANGUAGE plpgsql
SET search_path=pg_catalog,control_plane AS $guard$
BEGIN
 IF TG_OP='DELETE' OR OLD.outcome IS NOT NULL OR
  (to_jsonb(NEW)-ARRAY['outcome','observed_subject_digest','qualified_until','terminal_state','applied','target_host','target_login']) IS DISTINCT FROM
  (to_jsonb(OLD)-ARRAY['outcome','observed_subject_digest','qualified_until','terminal_state','applied','target_host','target_login']) THEN
  RAISE EXCEPTION 'SSH health receipt is immutable';
 END IF;
 RETURN NEW;
END $guard$;
-- +goose StatementEnd
RESET ROLE;

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
 RAISE EXCEPTION 'SSH target display requires a forward-only migration';
END $$;
-- +goose StatementEnd
