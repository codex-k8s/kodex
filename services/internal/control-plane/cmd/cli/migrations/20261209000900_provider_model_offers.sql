-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout = '8s';
SET LOCAL statement_timeout = '30s';

CREATE TABLE control_plane.provider_model_offer_revisions (
    organization_id uuid NOT NULL REFERENCES control_plane.organizations(id),
    provider_account_id uuid NOT NULL,
    actor_id uuid NOT NULL REFERENCES control_plane.subjects(id),
    offer_ref text NOT NULL CHECK (offer_ref ~ '^moffer_[A-Za-z0-9_-]{1,80}$'),
    model_id text NOT NULL CHECK (octet_length(model_id) BETWEEN 1 AND 256),
    plan_key text NOT NULL CHECK (plan_key ~ '^[a-z][a-z0-9_.-]{0,63}$'),
    version integer NOT NULL CHECK (version >= 1),
    archived boolean NOT NULL,
    spec jsonb NOT NULL CHECK (jsonb_typeof(spec) = 'object' AND octet_length(spec::text) <= 32768),
    catalog_provider_id text NOT NULL CHECK (octet_length(catalog_provider_id) <= 128),
    catalog_digest text NOT NULL CHECK (catalog_digest ~ '^([0-9a-f]{64})?$'),
    request_digest text NOT NULL CHECK (request_digest ~ '^[0-9a-f]{64}$'),
    idempotency_key text NOT NULL CHECK (octet_length(idempotency_key) BETWEEN 8 AND 128),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (organization_id, provider_account_id, offer_ref, version),
    FOREIGN KEY (organization_id, provider_account_id) REFERENCES control_plane.provider_accounts (organization_id, id),
    UNIQUE (organization_id, provider_account_id, model_id, plan_key, version),
    UNIQUE (organization_id, provider_account_id, actor_id, idempotency_key),
    CHECK ((catalog_provider_id = '') = (catalog_digest = ''))
);

REVOKE ALL ON control_plane.provider_model_offer_revisions FROM PUBLIC;
REVOKE UPDATE, DELETE, TRUNCATE, REFERENCES, TRIGGER
    ON control_plane.provider_model_offer_revisions FROM control_plane_runtime;
GRANT SELECT, INSERT ON control_plane.provider_model_offer_revisions TO control_plane_runtime;

RESET ROLE;

-- +goose Down
SELECT 1;
