-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout = '8s';
SET LOCAL statement_timeout = '30s';

-- Папка результата удаляется только вместе с её документом по проверенному внешнему ключу.
-- +goose StatementBegin
DO $vfs_result_files_purge$
DECLARE
    target oid := 'control_plane.purge_project_database(uuid,uuid,text)'::regprocedure;
    folder oid := 'control_plane.vfs_result_files'::regclass;
    artifact oid := 'control_plane.artifact_heads'::regclass;
    definition text;
    source text;
    privileges aclitem[];
    nodes oid[];
    node_count bigint;
    node_digest text;
    previous_node_count bigint;
    previous_node_digest text;
    edge_count bigint;
    edge_digest text;
    previous_edge_count bigint;
    previous_edge_digest text;
    old_nodes constant text := 'IF v_nodes <> 148 OR v_node_fingerprint <> ''c444cb289d81f8324e57f3e361318ce5'' THEN';
    old_edges constant text := 'IF v_edges <> 393 OR v_edge_fingerprint <> ''288179bf38e5715b1b666c896e565e5a'' THEN';
    new_nodes constant text := 'IF v_nodes <> 149 OR v_node_fingerprint <> ''eaa348324d064d4015715b65803f5ad1'' THEN';
    new_edges constant text := 'IF v_edges <> 394 OR v_edge_fingerprint <> ''ca11511fb56214a526f50d6997b6ce8d'' THEN';
BEGIN
    SELECT pg_get_functiondef(p.oid), p.prosrc, p.proacl INTO STRICT definition, source, privileges
    FROM pg_proc p
    WHERE p.oid = target AND p.proowner = 'control_plane_owner'::regrole AND p.prosecdef
      AND p.proconfig = ARRAY['search_path=pg_catalog'] AND p.provolatile = 'v'
      AND cardinality(p.proacl) = 2 AND p.proacl @> ARRAY[
          'control_plane_owner=X/control_plane_owner'::aclitem,
          'control_plane_runtime=X/control_plane_owner'::aclitem
      ];
    IF md5(source) <> '4291ada5c12b338bb134a1a2d80d7700'
       OR position(old_nodes IN definition) = 0 OR position(old_edges IN definition) = 0 THEN
        RAISE EXCEPTION 'Result folder project purge predecessor changed';
    END IF;

    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint fk
        JOIN pg_class child ON child.oid = fk.conrelid
        JOIN pg_attribute child_key ON child_key.attrelid = child.oid AND child_key.attname = 'artifact_id'
        JOIN pg_attribute parent_key ON parent_key.attrelid = fk.confrelid AND parent_key.attname = 'id'
        WHERE fk.conrelid = folder AND fk.confrelid = artifact
          AND child.relowner = 'control_plane_owner'::regrole AND child.relkind = 'r'
          AND fk.conname = 'vfs_result_files_artifact_id_fkey'
          AND fk.contype = 'f' AND fk.confdeltype = 'c' AND fk.confupdtype = 'a'
          AND fk.convalidated AND fk.conenforced AND NOT fk.condeferrable
          AND fk.conkey = ARRAY[child_key.attnum] AND fk.confkey = ARRAY[parent_key.attnum]
    ) THEN
        RAISE EXCEPTION 'Result folder project purge foreign key changed';
    END IF;

    WITH RECURSIVE graph(id) AS (
        SELECT 'control_plane.projects'::regclass::oid
        UNION
        SELECT fk.conrelid FROM graph JOIN pg_constraint fk ON fk.confrelid = graph.id
        WHERE fk.contype = 'f' AND fk.connamespace = 'control_plane'::regnamespace
    )
    SELECT array_agg(id) INTO nodes FROM graph;

    SELECT count(*), md5(string_agg(n.nspname || '.' || c.relname, E'\n' ORDER BY n.nspname, c.relname)),
        count(*) FILTER (WHERE c.oid <> folder),
        md5(string_agg(n.nspname || '.' || c.relname, E'\n' ORDER BY n.nspname, c.relname)
            FILTER (WHERE c.oid <> folder))
    INTO node_count, node_digest, previous_node_count, previous_node_digest
    FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
    WHERE c.oid = ANY(nodes);

    WITH edges AS (
        SELECT child.oid AS child_id, parent.oid AS parent_id,
            cn.nspname AS child_namespace, child.relname AS child_name, fk.conname,
            cn.nspname || '.' || child.relname || '|' || fk.conname || '|' ||
                pn.nspname || '.' || parent.relname || '|' || fk.confdeltype::text AS pin
        FROM pg_constraint fk
        JOIN pg_class child ON child.oid = fk.conrelid
        JOIN pg_namespace cn ON cn.oid = child.relnamespace
        JOIN pg_class parent ON parent.oid = fk.confrelid
        JOIN pg_namespace pn ON pn.oid = parent.relnamespace
        WHERE fk.contype = 'f' AND fk.conrelid = ANY(nodes) AND fk.confrelid = ANY(nodes)
    )
    SELECT count(*), md5(string_agg(pin, E'\n' ORDER BY child_namespace, child_name, conname)),
        count(*) FILTER (WHERE child_id <> folder AND parent_id <> folder),
        md5(string_agg(pin, E'\n' ORDER BY child_namespace, child_name, conname)
            FILTER (WHERE child_id <> folder AND parent_id <> folder))
    INTO edge_count, edge_digest, previous_edge_count, previous_edge_digest
    FROM edges;

    IF ROW(previous_node_count, previous_node_digest, previous_edge_count, previous_edge_digest) IS DISTINCT FROM
        ROW(148::bigint, 'c444cb289d81f8324e57f3e361318ce5', 393::bigint, '288179bf38e5715b1b666c896e565e5a')
       OR ROW(node_count, node_digest, edge_count, edge_digest) IS DISTINCT FROM
        ROW(149::bigint, 'eaa348324d064d4015715b65803f5ad1', 394::bigint, 'ca11511fb56214a526f50d6997b6ce8d') THEN
        RAISE EXCEPTION 'Result folder project purge graph changed';
    END IF;
    IF EXISTS (
        SELECT 1 FROM pg_constraint fk
        WHERE fk.contype = 'f' AND fk.confdeltype = 'a' AND NOT fk.condeferrable
          AND fk.conrelid = ANY(nodes) AND fk.confrelid = ANY(nodes)
    ) THEN
        RAISE EXCEPTION 'Result folder project purge graph cannot defer constraints';
    END IF;

    EXECUTE replace(replace(definition, old_nodes, new_nodes), old_edges, new_edges);
    IF NOT EXISTS (
        SELECT 1 FROM pg_proc p WHERE p.oid = target
          AND p.proowner = 'control_plane_owner'::regrole AND p.prosecdef
          AND p.proconfig = ARRAY['search_path=pg_catalog'] AND p.provolatile = 'v'
          AND p.proacl IS NOT DISTINCT FROM privileges
          AND md5(p.prosrc) = 'dabcb63eb646e98eb28e04af39d8ede3'
    ) THEN
        RAISE EXCEPTION 'Result folder project purge readback failed';
    END IF;
END $vfs_result_files_purge$;
-- +goose StatementEnd

RESET ROLE;

-- +goose Down
-- +goose StatementBegin
DO $vfs_result_files_purge_forward_only$
BEGIN
    RAISE EXCEPTION 'Result folder project purge migration is forward-only';
END $vfs_result_files_purge_forward_only$;
-- +goose StatementEnd
