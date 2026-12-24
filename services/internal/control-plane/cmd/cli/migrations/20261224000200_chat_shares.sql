-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout = '8s';
SET LOCAL statement_timeout = '30s';

CREATE TABLE control_plane.chat_shares (
    organization_id uuid NOT NULL REFERENCES control_plane.organizations(id),
    session_id uuid NOT NULL REFERENCES control_plane.sessions(id) ON DELETE CASCADE,
    author_id uuid NOT NULL REFERENCES control_plane.subjects(id),
    version bigint NOT NULL CHECK (version BETWEEN 2 AND 9007199254740991),
    audience text NOT NULL CHECK (audience IN ('PRIVATE','PROJECT','MEMBERS')),
    recipients text[] NOT NULL DEFAULT '{}',
    last_request_sha256 text NOT NULL CHECK (last_request_sha256 ~ '^[0-9a-f]{64}$'),
    last_idempotency_key text NOT NULL CHECK (char_length(last_idempotency_key) BETWEEN 8 AND 128),
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (organization_id, session_id),
    CHECK (array_position(recipients,NULL) IS NULL AND cardinality(recipients)<=500
           AND (audience='MEMBERS')=(cardinality(recipients)>0))
);

REVOKE ALL ON control_plane.chat_shares FROM PUBLIC;
REVOKE UPDATE, DELETE ON control_plane.chat_shares FROM control_plane_runtime;
GRANT SELECT, INSERT ON control_plane.chat_shares TO control_plane_runtime;
GRANT UPDATE (version, audience, recipients, last_request_sha256, last_idempotency_key, updated_at)
    ON control_plane.chat_shares TO control_plane_runtime;

-- Общий источник для выбора получателей, проверки адресной ссылки и выдачи списка.
-- +goose StatementBegin
CREATE FUNCTION control_plane.chat_project_access(tenant uuid, actor uuid, target_project uuid)
RETURNS boolean LANGUAGE sql STABLE SECURITY INVOKER SET search_path=pg_catalog, control_plane AS $$
    SELECT EXISTS (
        SELECT 1 FROM control_plane.projects project
        JOIN control_plane.subjects subject ON subject.organization_id=project.organization_id
          AND subject.id=actor AND subject.active AND subject.kind='USER'
        WHERE project.organization_id=tenant AND project.id=target_project AND project.lifecycle='ACTIVE'
          AND control_plane.catalog_resource_visible(tenant,actor,'project.view','PROJECT',
              project.id,project.id,project.created_by,'{}'::jsonb,statement_timestamp())
    )
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION control_plane.chat_project_access(uuid,uuid,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION control_plane.chat_project_access(uuid,uuid,uuid) TO control_plane_runtime;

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
    IF encode(sha256(convert_to(original,'UTF8')),'hex') <> '274ccf4807274092783c7c8ab52ec658898004a3d4603f4bc2d3a2386ae6d667' THEN
        RAISE EXCEPTION 'Unexpected project purge predecessor';
    END IF;
    repaired := replace(replace(original,
        'IF v_nodes <> 153 OR v_node_fingerprint <> ''d504f5d8312d3697e3276975485ae3c5'' THEN',
        'IF v_nodes <> 154 OR v_node_fingerprint <> ''ae41e4be227bf48737de3a15a049c61d'' THEN'),
        'IF v_edges <> 399 OR v_edge_fingerprint <> ''c7a2dc8e04fb6326b86ca3b201d2fab0'' THEN',
        'IF v_edges <> 400 OR v_edge_fingerprint <> ''8593dca0782a988fbe0c89db3ab0c7a5'' THEN');
    EXECUTE 'DO $verify$ DECLARE v_nodes integer; v_node_fingerprint text; v_edges integer; v_edge_fingerprint text; BEGIN '
            || substr(repaired, position('    WITH RECURSIVE nodes(relation_id) AS (' IN repaired),
            position('    v_transaction_id := pg_current_xact_id();' IN repaired)-position('    WITH RECURSIVE nodes(relation_id) AS (' IN repaired))
            || 'END $verify$';
    EXECUTE replace(definition,original,repaired);
    IF NOT EXISTS (SELECT 1 FROM pg_proc p WHERE p.oid=target AND to_jsonb(p)-'prosrc'=attributes AND p.prosrc=repaired) THEN
        RAISE EXCEPTION 'Chat sharing purge replacement mismatch';
    END IF;
END $graph$;
-- +goose StatementEnd
RESET ROLE;

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
    RAISE EXCEPTION 'Chat sharing migration is forward-only';
END $$;
-- +goose StatementEnd
