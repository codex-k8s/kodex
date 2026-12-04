-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout='8s';
SET LOCAL statement_timeout='45s';

CREATE TABLE control_plane.installation_maintenance (
    singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
    enabled boolean NOT NULL DEFAULT false,
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    changed_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
INSERT INTO control_plane.installation_maintenance DEFAULT VALUES;
REVOKE ALL ON control_plane.installation_maintenance FROM PUBLIC,control_plane_runtime;
GRANT SELECT, UPDATE(enabled,version,changed_at) ON control_plane.installation_maintenance TO control_plane_runtime;

RESET ROLE;

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
    RAISE EXCEPTION 'installation maintenance schema is forward-only';
END $$;
-- +goose StatementEnd
