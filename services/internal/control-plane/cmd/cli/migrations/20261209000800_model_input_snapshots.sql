-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout = '8s';
SET LOCAL statement_timeout = '30s';

CREATE TABLE control_plane.model_input_snapshot_parts (
    organization_id uuid NOT NULL REFERENCES control_plane.organizations(id) ON DELETE CASCADE,
    run_id uuid NOT NULL REFERENCES control_plane.runs(id) ON DELETE CASCADE,
    runtime_revision_id uuid NOT NULL REFERENCES control_plane.runtime_revisions(id) ON DELETE CASCADE,
    request_ref text NOT NULL CHECK (request_ref ~ '^request_[a-f0-9]{48}$'),
    part_index integer NOT NULL CHECK (part_index BETWEEN 0 AND 63),
    part_count integer NOT NULL CHECK (part_count BETWEEN 1 AND 64 AND part_index < part_count),
    phase text NOT NULL CHECK (phase IN ('NORMAL','COMPACTION','AUXILIARY')),
    request_kind text NOT NULL CHECK (request_kind IN ('primary','compaction','generate','title')),
    capture_status text NOT NULL CHECK (capture_status IN ('CAPTURED','SIZE_LIMIT','STRUCTURE_LIMIT')),
    occurred_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    content_sha256 text NOT NULL,
    total_bytes bigint NOT NULL CHECK (total_bytes >= 0),
    content bytea NOT NULL CHECK (octet_length(content) <= 32768),
    PRIMARY KEY (organization_id, runtime_revision_id, request_ref, part_index),
    CHECK (expires_at = occurred_at + interval '7 days'),
    CHECK (
        (capture_status = 'CAPTURED' AND total_bytes BETWEEN 1 AND 2097152 AND content_sha256 ~ '^[a-f0-9]{64}$'
            AND part_count = (total_bytes + 32767) / 32768
            AND octet_length(content) = LEAST(32768, total_bytes - part_index * 32768))
        OR (capture_status <> 'CAPTURED' AND part_index = 0 AND part_count = 1 AND content_sha256 = '' AND octet_length(content) = 0)
    )
);

CREATE INDEX model_input_snapshot_parts_by_run ON control_plane.model_input_snapshot_parts
    (organization_id, run_id, occurred_at DESC, request_ref DESC) WHERE part_index = 0;
CREATE INDEX model_input_snapshot_parts_expiry ON control_plane.model_input_snapshot_parts (expires_at, organization_id);

REVOKE ALL ON control_plane.model_input_snapshot_parts FROM PUBLIC;
GRANT SELECT, INSERT, DELETE ON control_plane.model_input_snapshot_parts TO control_plane_runtime;
RESET ROLE;

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN RAISE EXCEPTION 'Model input snapshot migration is forward-only'; END $$;
-- +goose StatementEnd
