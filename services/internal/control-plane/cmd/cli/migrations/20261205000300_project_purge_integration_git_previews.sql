-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout = '8s';
SET LOCAL statement_timeout = '30s';

-- Предпросмотр зависит от точной работы источника и входит в граф удаления проекта.
ALTER TABLE control_plane.integration_git_source_previews
  ALTER CONSTRAINT integration_git_source_previe_work_ref_source_id_organizat_fkey
  DEFERRABLE INITIALLY IMMEDIATE;

-- +goose StatementBegin
DO $git_preview_purge$
DECLARE
    target oid := 'control_plane.purge_project_database(uuid,uuid,text)'::regprocedure;
    definition text;
    source text;
    nodes oid[];
    node_count integer;
    edge_count integer;
    nodes_digest text;
    edges_digest text;
    old_nodes text := 'IF v_nodes <> 141 OR v_node_fingerprint <> ''d60095ab798f1d0ee76330582b6bd207'' THEN';
    old_edges text := 'IF v_edges <> 379 OR v_edge_fingerprint <> ''022ba6437e9b089315b4bec6f8521321'' THEN';
    new_nodes text := 'IF v_nodes <> 142 OR v_node_fingerprint <> ''acfb09091f79bf4f271b28f41cc7b40e'' THEN';
    new_edges text := 'IF v_edges <> 380 OR v_edge_fingerprint <> ''7f0d82211d4b7ff13ccfae61a15b47e2'' THEN';
BEGIN
    SELECT pg_get_functiondef(p.oid), p.prosrc INTO STRICT definition, source
    FROM pg_proc p
    WHERE p.oid = target AND p.proowner = 'control_plane_owner'::regrole AND p.prosecdef
      AND p.proconfig = ARRAY['search_path=pg_catalog'] AND p.provolatile = 'v'
      AND has_function_privilege('control_plane_runtime', p.oid, 'EXECUTE');
    IF md5(source) <> 'f8fbeee1450fced05d6ed43934cdaa9c'
       OR position(old_nodes IN definition) = 0 OR position(old_edges IN definition) = 0 THEN
        RAISE EXCEPTION 'Git preview project purge predecessor changed';
    END IF;

    WITH RECURSIVE graph(id) AS (
        SELECT 'control_plane.projects'::regclass::oid
        UNION
        SELECT fk.conrelid FROM graph JOIN pg_constraint fk ON fk.confrelid = graph.id
        WHERE fk.contype = 'f' AND fk.connamespace = 'control_plane'::regnamespace
    )
    SELECT array_agg(id) INTO nodes FROM graph;
    SELECT count(*), md5(string_agg(n.nspname || '.' || c.relname, E'\n' ORDER BY n.nspname, c.relname))
    INTO node_count, nodes_digest
    FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
    WHERE c.oid = ANY(nodes);
    SELECT count(*), md5(string_agg(
        cn.nspname || '.' || child.relname || '|' || fk.conname || '|' ||
        pn.nspname || '.' || parent.relname || '|' || fk.confdeltype::text,
        E'\n' ORDER BY cn.nspname, child.relname, fk.conname))
    INTO edge_count, edges_digest
    FROM pg_constraint fk
    JOIN pg_class child ON child.oid = fk.conrelid
    JOIN pg_namespace cn ON cn.oid = child.relnamespace
    JOIN pg_class parent ON parent.oid = fk.confrelid
    JOIN pg_namespace pn ON pn.oid = parent.relnamespace
    WHERE fk.contype = 'f' AND fk.conrelid = ANY(nodes) AND fk.confrelid = ANY(nodes);
    IF ROW(node_count, nodes_digest, edge_count, edges_digest) IS DISTINCT FROM
        ROW(142, 'acfb09091f79bf4f271b28f41cc7b40e', 380, '7f0d82211d4b7ff13ccfae61a15b47e2') THEN
        RAISE EXCEPTION 'Git preview project purge successor graph changed';
    END IF;
    IF EXISTS (
        SELECT 1 FROM pg_constraint fk
        WHERE fk.contype = 'f' AND fk.confdeltype = 'a' AND NOT fk.condeferrable
          AND fk.conrelid = ANY(nodes) AND fk.confrelid = ANY(nodes)
    ) THEN
        RAISE EXCEPTION 'Git preview project purge successor graph cannot defer constraints';
    END IF;

    EXECUTE replace(replace(definition, old_nodes, new_nodes), old_edges, new_edges);
    IF NOT EXISTS (SELECT 1 FROM pg_proc p WHERE p.oid = target
                   AND p.prosrc = replace(replace(source, old_nodes, new_nodes), old_edges, new_edges)) THEN
        RAISE EXCEPTION 'Git preview project purge readback failed';
    END IF;
END $git_preview_purge$;
-- +goose StatementEnd

RESET ROLE;

-- +goose Down
-- +goose StatementBegin
DO $git_preview_purge_forward_only$
BEGIN
    RAISE EXCEPTION 'Git preview project purge migration is forward-only';
END $git_preview_purge_forward_only$;
-- +goose StatementEnd
