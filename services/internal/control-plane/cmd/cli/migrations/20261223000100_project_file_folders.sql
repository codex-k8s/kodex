-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout='8s';
SET LOCAL statement_timeout='45s';

CREATE TABLE control_plane.project_file_folders (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id uuid NOT NULL REFERENCES control_plane.projects(id) ON DELETE CASCADE,
    parent_path text NOT NULL,
    name text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 120 AND name NOT IN ('.','..') AND strpos(name, '/')=0),
    path text GENERATED ALWAYS AS (parent_path || '/dir:' || name) STORED,
    created_by uuid NOT NULL,
    request_digest bytea NOT NULL,
    created_at timestamptz NOT NULL DEFAULT transaction_timestamp(),
    UNIQUE (project_id, path),
    UNIQUE (project_id, created_by, request_digest),
    CHECK (octet_length(path) <= 1000)
);
CREATE UNIQUE INDEX project_file_folder_name ON control_plane.project_file_folders(project_id,parent_path,lower(name));
CREATE TABLE control_plane.project_file_locations (
    artifact_id uuid PRIMARY KEY REFERENCES control_plane.artifact_heads(id) ON DELETE CASCADE,
    folder_id uuid NOT NULL REFERENCES control_plane.project_file_folders(id) ON DELETE CASCADE
);
CREATE INDEX project_file_locations_parent ON control_plane.project_file_locations(folder_id);
REVOKE ALL ON control_plane.project_file_folders, control_plane.project_file_locations FROM control_plane_runtime;
GRANT SELECT, INSERT ON control_plane.project_file_folders, control_plane.project_file_locations TO control_plane_runtime;
-- Меняются только две контрольные суммы графа и число рёбер и узлов.
-- Сохраняются проверки границ установки и отложенных внешних ключей.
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
    IF encode(sha256(convert_to(original,'UTF8')),'hex') <> 'df5b75c3ad3cf665f30c790ac7bafa1de85b82bfac0e582f7f04749eb02ea253' THEN
        RAISE EXCEPTION 'Unexpected project purge predecessor';
    END IF;
    repaired := replace(replace(original,
        'IF v_nodes <> 151 OR v_node_fingerprint <> ''060bf9b40e823cef9e75fa5a6b417e02'' THEN',
        'IF v_nodes <> 153 OR v_node_fingerprint <> ''d504f5d8312d3697e3276975485ae3c5'' THEN'),
        'IF v_edges <> 396 OR v_edge_fingerprint <> ''37bb19100783629752a545496bec6014'' THEN',
        'IF v_edges <> 399 OR v_edge_fingerprint <> ''c7a2dc8e04fb6326b86ca3b201d2fab0'' THEN');
    EXECUTE 'DO $verify$ DECLARE v_nodes integer; v_node_fingerprint text; v_edges integer; v_edge_fingerprint text; BEGIN '
            || substr(repaired, position('    WITH RECURSIVE nodes(relation_id) AS (' IN repaired),
            position('    v_transaction_id := pg_current_xact_id();' IN repaired)-position('    WITH RECURSIVE nodes(relation_id) AS (' IN repaired))
            || 'END $verify$';
    EXECUTE replace(definition,original,repaired);
    IF NOT EXISTS (SELECT 1 FROM pg_proc p WHERE p.oid=target AND to_jsonb(p)-'prosrc'=attributes AND p.prosrc=repaired) THEN
        RAISE EXCEPTION 'Project folder purge replacement mismatch';
    END IF;
END $graph$;
-- +goose StatementEnd
RESET ROLE;

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
    RAISE EXCEPTION 'Project file folders migration is forward-only';
END $$;
-- +goose StatementEnd
