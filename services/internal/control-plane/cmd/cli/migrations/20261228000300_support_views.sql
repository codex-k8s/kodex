-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout = '8s';
SET LOCAL statement_timeout = '30s';

INSERT INTO control_plane.permission_registry
    (permission_key, name_key, description_key, risk, allowed_scopes, resource_kinds, owner_condition_supported)
VALUES ('support.view', 'i18n:PERMISSION_SUPPORT_VIEW_NAME', 'i18n:PERMISSION_SUPPORT_VIEW_DESCRIPTION',
        'ADMIN', ARRAY['ORGANIZATION'], ARRAY['ORGANIZATION'], false);

-- Причина остаётся в защищённой записи сеанса. В общий журнал попадает только ссылка.
CREATE TABLE control_plane.support_views (
    ref text PRIMARY KEY CHECK (ref ~ '^[A-Za-z0-9_-]{8,96}$'),
    organization_id uuid NOT NULL REFERENCES control_plane.organizations(id),
    actor_id uuid NOT NULL REFERENCES control_plane.subjects(id),
    subject_id uuid NOT NULL REFERENCES control_plane.subjects(id),
    session_digest text NOT NULL CHECK (session_digest ~ '^[0-9a-f]{64}$'),
    request_digest text NOT NULL CHECK (request_digest ~ '^[0-9a-f]{64}$'),
    reason text NOT NULL CHECK (char_length(btrim(reason)) BETWEEN 1 AND 500),
    state text NOT NULL DEFAULT 'ACTIVE' CHECK (state IN ('ACTIVE','STOPPED','EXPIRED','REVOKED')),
    started_at timestamptz NOT NULL DEFAULT statement_timestamp(),
    expires_at timestamptz NOT NULL DEFAULT statement_timestamp() + interval '10 minutes',
    ended_at timestamptz,
    CHECK (actor_id <> subject_id),
    CHECK (expires_at = started_at + interval '10 minutes'),
    CHECK ((state = 'ACTIVE') = (ended_at IS NULL)),
    UNIQUE (organization_id, actor_id, session_digest, request_digest),
    UNIQUE (organization_id, actor_id, ref)
);
CREATE UNIQUE INDEX support_views_active_session
    ON control_plane.support_views (organization_id,actor_id,session_digest)
    WHERE state = 'ACTIVE';
CREATE INDEX support_views_recent
    ON control_plane.support_views (organization_id,actor_id,session_digest,started_at DESC);

CREATE TABLE control_plane.support_view_events (
    audit_ref text PRIMARY KEY REFERENCES control_plane.audit_events(ref),
    organization_id uuid NOT NULL REFERENCES control_plane.organizations(id),
    actor_id uuid NOT NULL REFERENCES control_plane.subjects(id),
    subject_id uuid REFERENCES control_plane.subjects(id),
    view_ref text,
    operation text NOT NULL CHECK (char_length(operation) BETWEEN 1 AND 256),
    event_kind text NOT NULL CHECK (event_kind IN ('START','STOP','EXPIRED','REVOKED','READ','DENIED')),
    CHECK (event_kind = 'DENIED' OR (subject_id IS NOT NULL AND view_ref IS NOT NULL)),
    FOREIGN KEY (organization_id, actor_id, view_ref)
        REFERENCES control_plane.support_views (organization_id, actor_id, ref)
);
CREATE INDEX support_view_events_by_view ON control_plane.support_view_events (view_ref);
REVOKE ALL ON control_plane.support_views, control_plane.support_view_events FROM PUBLIC;
GRANT SELECT, INSERT, UPDATE(state,ended_at) ON control_plane.support_views TO control_plane_runtime;
GRANT INSERT ON control_plane.support_view_events TO control_plane_runtime;

RESET ROLE;
-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
    RAISE EXCEPTION 'Support access history is forward-only';
END $$;
-- +goose StatementEnd
