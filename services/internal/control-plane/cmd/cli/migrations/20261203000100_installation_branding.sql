-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout='8s';
SET LOCAL statement_timeout='45s';

ALTER TABLE control_plane.organizations
    ADD COLUMN branding_display_name text NOT NULL DEFAULT '' CHECK (char_length(branding_display_name) <= 80),
    ADD COLUMN branding_logo_png bytea NOT NULL DEFAULT '' CHECK (octet_length(branding_logo_png) <= 262144),
    ADD COLUMN branding_version bigint NOT NULL DEFAULT 1 CHECK (branding_version > 0);

RESET ROLE;

-- +goose Down
-- +goose StatementBegin
DO $migration$
BEGIN
    RAISE EXCEPTION 'installation branding migration is forward-only';
END;
$migration$;
-- +goose StatementEnd
