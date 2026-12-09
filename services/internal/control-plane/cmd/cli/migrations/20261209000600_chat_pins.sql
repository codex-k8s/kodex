-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout = '8s';
SET LOCAL statement_timeout = '30s';

CREATE TABLE control_plane.chat_pins (
    organization_id uuid NOT NULL REFERENCES control_plane.organizations(id),
    subject_id uuid NOT NULL REFERENCES control_plane.subjects(id),
    version bigint NOT NULL CHECK (version BETWEEN 2 AND 9007199254740991),
    items jsonb NOT NULL CHECK (jsonb_typeof(items) = 'array' AND jsonb_array_length(items) <= 50),
    last_request_sha256 text NOT NULL CHECK (last_request_sha256 ~ '^[0-9a-f]{64}$'),
    last_idempotency_key text NOT NULL CHECK (char_length(last_idempotency_key) BETWEEN 8 AND 128),
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (organization_id, subject_id)
);

REVOKE ALL ON control_plane.chat_pins FROM PUBLIC;
REVOKE UPDATE, DELETE ON control_plane.chat_pins FROM control_plane_runtime;
GRANT SELECT, INSERT ON control_plane.chat_pins TO control_plane_runtime;
GRANT UPDATE (version, items, last_request_sha256, last_idempotency_key, updated_at)
    ON control_plane.chat_pins TO control_plane_runtime;

RESET ROLE;

-- +goose Down
SELECT 1;
