-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL search_path = pg_catalog, public;
SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '20s';

-- Пока статистика новой установки не обновлена, план EXISTS может проверять
-- права на все запуски для каждого файла. Сначала выбираем точный запуск
-- этого результата. Проверка доступа выполняется в том же снимке для каждой
-- строки, как при захвате, так и при чтении замороженного каталога.
-- +goose StatementBegin
DO $run_target$
DECLARE
    predicate constant regprocedure := 'control_plane.runtime_file_source_visible_revision(uuid,uuid,uuid,uuid,uuid,text,text,uuid,uuid)'::regprocedure;
    previous constant text := $before$AND EXISTS (SELECT 1 FROM control_plane.catalog_access_targets run_target
                WHERE run_target.organization_id=p_tenant AND run_target.kind='RUN' AND run_target.id=file.run_id
                  AND control_plane.catalog_resource_visible($before$;
    replacement constant text := $after$AND EXISTS (
                WITH exact_run AS MATERIALIZED (
                    SELECT id,project_id,owner_id,related_ids
                    FROM control_plane.catalog_access_targets run_target
                    WHERE run_target.organization_id=p_tenant AND run_target.kind='RUN' AND run_target.id=file.run_id
                )
                SELECT 1 FROM exact_run run_target
                WHERE control_plane.catalog_resource_visible($after$;
    original text;
    attributes jsonb;
    definition text;
BEGIN
    SELECT p.prosrc, to_jsonb(p)-'prosrc', pg_get_functiondef(p.oid)
      INTO STRICT original, attributes, definition
      FROM pg_proc p WHERE p.oid=predicate;
    IF md5(original) <> '6aa7b444d00bc212526ee2119840fb42'
       OR length(definition)-length(replace(definition,previous,'')) <> length(previous) THEN
        RAISE EXCEPTION 'Runtime file visibility predecessor changed';
    END IF;
    EXECUTE replace(definition,previous,replacement);
    -- Все свойства pg_proc, включая OID, владельца, ACL, параметры и режим
    -- безопасности, должны совпасть. В теле допустима только указанная замена.
    IF NOT EXISTS (
        SELECT 1 FROM pg_proc p
        WHERE p.oid=predicate AND to_jsonb(p)-'prosrc'=attributes
          AND p.prosrc=replace(original,previous,replacement)
    ) THEN
        RAISE EXCEPTION 'Runtime file visibility replacement mismatch';
    END IF;
END $run_target$;
-- +goose StatementEnd

-- Связи установки с назначением владельца входят в граф проекта через
-- access_bindings. Они проверяются немедленно и никогда не дают права
-- удалить состояние установки. Прежние миграции и сами ключи не меняются.
-- +goose StatementBegin
DO $project_boundary$
DECLARE
    target constant regprocedure := 'control_plane.purge_project_database(uuid,uuid,text)'::regprocedure;
    old_nodes constant text := 'IF v_nodes <> 149 OR v_node_fingerprint <> ''eaa348324d064d4015715b65803f5ad1'' THEN';
    old_edges constant text := 'IF v_edges <> 394 OR v_edge_fingerprint <> ''ca11511fb56214a526f50d6997b6ce8d'' THEN';
    new_nodes constant text := 'IF v_nodes <> 151 OR v_node_fingerprint <> ''060bf9b40e823cef9e75fa5a6b417e02'' THEN';
    new_edges constant text := 'IF v_edges <> 396 OR v_edge_fingerprint <> ''37bb19100783629752a545496bec6014'' THEN';
    first_graph constant text := '    WITH RECURSIVE nodes(relation_id) AS (';
    deferred_graph constant text := E'    IF EXISTS (\n      WITH RECURSIVE nodes(relation_id) AS (';
    begin_purge constant text := '    v_transaction_id := pg_current_xact_id();';
    table_check constant text := E'        ORDER BY target.relation_id\n    LOOP';
    immediate_keys constant text := $keys$    IF (
        WITH RECURSIVE nodes(id) AS (
            SELECT 'control_plane.projects'::regclass::oid UNION
            SELECT c.conrelid FROM nodes n JOIN pg_constraint c ON c.confrelid=n.id
            WHERE c.contype='f' AND c.connamespace='control_plane'::regnamespace
        )
        SELECT count(*)=2 AND count(DISTINCT fk.conrelid)=2 AND bool_and((
            fk.conrelid IN ('control_plane.installation_backup'::regclass,
                            'control_plane.installation_availability'::regclass)
            AND fk.confrelid='control_plane.access_bindings'::regclass
            AND child.relowner='control_plane_owner'::regrole AND child.relkind='r'
            AND fk.conname=child.relname || '_binding_id_fkey'
            AND fk.convalidated AND fk.conenforced AND fk.confupdtype='a'
            AND fk.conkey=ARRAY[(SELECT attnum FROM pg_attribute
                WHERE attrelid=fk.conrelid AND attname='binding_id' AND NOT attisdropped)]
            AND fk.confkey=ARRAY[(SELECT attnum FROM pg_attribute
                WHERE attrelid=fk.confrelid AND attname='id' AND NOT attisdropped)]
        ) IS TRUE)
        FROM pg_constraint fk JOIN pg_class child ON child.oid=fk.conrelid
        WHERE fk.contype='f' AND fk.confdeltype='a' AND NOT fk.condeferrable
          AND fk.conrelid IN (SELECT id FROM nodes) AND fk.confrelid IN (SELECT id FROM nodes)
    ) IS DISTINCT FROM true THEN
        RAISE EXCEPTION 'project purge deferred foreign-key graph changed';
    END IF;
$keys$;
    protect_installation constant text := $protect$
        IF v_table.relation_id IN ('control_plane.installation_backup'::regclass,
                                   'control_plane.installation_availability'::regclass) THEN
            RAISE EXCEPTION 'project purge crossed installation boundary';
        END IF;$protect$;
    original text;
    attributes jsonb;
    definition text;
    old_graph text;
    new_graph text;
    repaired text;
BEGIN
    SELECT p.prosrc, to_jsonb(p)-'prosrc', pg_get_functiondef(p.oid)
      INTO STRICT original, attributes, definition
      FROM pg_proc p
      WHERE p.oid=target AND p.proowner='control_plane_owner'::regrole AND p.prosecdef
        AND p.proconfig=ARRAY['search_path=pg_catalog'] AND p.provolatile='v'
        AND cardinality(p.proacl)=2 AND p.proacl @> ARRAY[
            'control_plane_owner=X/control_plane_owner'::aclitem,
            'control_plane_runtime=X/control_plane_owner'::aclitem
        ];
    IF encode(sha256(convert_to(original,'UTF8')),'hex') <> '446607a2ac1669e8c16a8dd665c0b56ff93d51d3a0aa173fe1cda17261204bd2'
       OR position(old_nodes IN original)=0 OR position(old_edges IN original)=0
       OR position(table_check IN original)=0 THEN
        RAISE EXCEPTION 'Installation project purge predecessor changed';
    END IF;

    -- Выполняем тот же фрагмент проверки графа до обновления функции,
    -- без обращения к проектам, квитанциям или данным установки.
    old_graph := substr(original,position(first_graph IN original),
                        position(begin_purge IN original)-position(first_graph IN original));
    new_graph := replace(replace(left(old_graph,position(deferred_graph IN old_graph)-1),
                                 old_nodes,new_nodes),old_edges,new_edges) || immediate_keys;
    repaired := replace(replace(original,old_graph,new_graph),table_check,table_check || protect_installation);
    IF encode(sha256(convert_to(repaired,'UTF8')),'hex') <> 'df5b75c3ad3cf665f30c790ac7bafa1de85b82bfac0e582f7f04749eb02ea253' THEN
        RAISE EXCEPTION 'Installation project purge body mismatch';
    END IF;
    EXECUTE 'DO $verify$ DECLARE v_nodes integer; v_node_fingerprint text; v_edges integer; v_edge_fingerprint text; BEGIN '
            || new_graph || 'END $verify$';

    EXECUTE replace(definition,original,repaired);
    IF NOT EXISTS (
        SELECT 1 FROM pg_proc p
        WHERE p.oid=target AND to_jsonb(p)-'prosrc'=attributes AND p.prosrc=repaired
    ) THEN
        RAISE EXCEPTION 'Installation project purge replacement mismatch';
    END IF;
END $project_boundary$;
-- +goose StatementEnd

RESET ROLE;

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
    RAISE EXCEPTION 'Runtime file run target migration is forward-only';
END $$;
-- +goose StatementEnd
