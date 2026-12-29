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
    credential_revision bigint NOT NULL CHECK (credential_revision BETWEEN 1 AND 9007199254740991),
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
    audit_ref text PRIMARY KEY REFERENCES control_plane.audit_events(ref) DEFERRABLE INITIALLY IMMEDIATE,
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


-- +goose StatementBegin
DO $graph$
DECLARE
    target constant regprocedure := 'control_plane.purge_project_database(uuid,uuid,text)'::regprocedure;
    original text;
    definition text;
    attributes jsonb;
    repaired text;
BEGIN
    SELECT p.prosrc, pg_get_functiondef(p.oid), to_jsonb(p)-'prosrc'
      INTO STRICT original, definition, attributes FROM pg_proc p WHERE p.oid=target;
    IF encode(sha256(convert_to(original,'UTF8')),'hex') <> 'a850c0aa6b57780a4d898539f2a70b747fcde02c5a6cf586806ba7f4d5cceaa5' THEN
        RAISE EXCEPTION 'Unexpected project purge predecessor';
    END IF;
    repaired := replace(replace(original,
        'IF v_nodes <> 157 OR v_node_fingerprint <> ''6ed7fadd3b713a065fd999ddf87efeeb'' THEN',
        'IF v_nodes <> 158 OR v_node_fingerprint <> ''582917772831c9b6edf4cb843c21a186'' THEN'),
        'IF v_edges <> 405 OR v_edge_fingerprint <> ''cd5a68a731ed50fbe432aaf23e1ed999'' THEN',
        'IF v_edges <> 406 OR v_edge_fingerprint <> ''91c807ff5899c14d030a40c8785c7758'' THEN');
    EXECUTE 'DO $verify$ DECLARE v_nodes integer; v_node_fingerprint text; v_edges integer; v_edge_fingerprint text; BEGIN '
            || substr(repaired, position('    WITH RECURSIVE nodes(relation_id) AS (' IN repaired),
            position('    v_transaction_id := pg_current_xact_id();' IN repaired)-position('    WITH RECURSIVE nodes(relation_id) AS (' IN repaired))
            || 'END $verify$';
    EXECUTE replace(definition,original,repaired);
    IF NOT EXISTS (SELECT 1 FROM pg_proc p WHERE p.oid=target AND to_jsonb(p)-'prosrc'=attributes AND p.prosrc=repaired) THEN
        RAISE EXCEPTION 'Support view audit purge replacement mismatch';
    END IF;
END $graph$;
-- +goose StatementEnd
RESET ROLE;
-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
    RAISE EXCEPTION 'Support access history is forward-only';
END $$;
-- +goose StatementEnd
