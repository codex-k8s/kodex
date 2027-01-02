-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout='8s';
SET LOCAL statement_timeout='45s';

-- Отдельное право. Существующие пользовательские роли, администраторы и участники проекта не расширяются.
INSERT INTO control_plane.permission_registry(permission_key,name_key,description_key,risk,allowed_scopes,resource_kinds,owner_condition_supported)
VALUES ('run.retry','i18n:PERMISSION_RUN_RETRY_NAME','i18n:PERMISSION_RUN_RETRY_DESCRIPTION','ADMIN',
        ARRAY['ORGANIZATION','PROJECT','RESOURCE_KIND','RESOURCE_INSTANCE'],ARRAY['RUN'],false);

-- +goose StatementBegin
DO $$
DECLARE previous record; next_id uuid;
BEGIN
 FOR previous IN
   SELECT role.id,role.organization_id,role.current_version_id,v.revision,
          v.name,v.description,v.permission_keys,v.allowed_scopes,v.created_by
   FROM control_plane.application_roles role
   JOIN control_plane.application_role_versions v ON v.id=role.current_version_id AND v.organization_id=role.organization_id AND v.role_id=role.id
   WHERE role.stable_key='OWNER' AND role.kind='SYSTEM' AND NOT ('run.retry'=ANY(v.permission_keys))
   FOR UPDATE OF role
 LOOP
   INSERT INTO control_plane.application_role_versions(ref,organization_id,role_id,revision,name,description,permission_keys,allowed_scopes,change_comment,created_by)
   VALUES ('arv_retry_'||replace(gen_random_uuid()::text,'-',''),previous.organization_id,previous.id,previous.revision+1,
           previous.name,previous.description,ARRAY(SELECT DISTINCT k FROM unnest(previous.permission_keys||ARRAY['run.retry']) k ORDER BY k),
           previous.allowed_scopes,'i18n:SYSTEM_ROLE_BOOTSTRAP',previous.created_by)
   RETURNING id INTO next_id;
   UPDATE control_plane.application_roles SET current_version_id=next_id,version=version+1,updated_at=clock_timestamp()
      WHERE id=previous.id;
   UPDATE control_plane.access_bindings SET role_version_id=next_id,version=version+1,updated_at=clock_timestamp()
      WHERE organization_id=previous.organization_id AND role_version_id=previous.current_version_id AND state='ACTIVE';
 END LOOP;
END $$;
-- +goose StatementEnd

-- Запись принадлежит прежней попытке. Новая аренда выдаётся штатно, без изменения старых записей.
CREATE TABLE control_plane.coordinator_failures (
    node_id uuid PRIMARY KEY REFERENCES control_plane.run_nodes(id) ON DELETE CASCADE,
    lease_id uuid NOT NULL UNIQUE REFERENCES control_plane.runtime_leases(id) ON DELETE CASCADE,
    failure_phase text NOT NULL,
    effect_state text NOT NULL,
    retry_disposition text NOT NULL,
    retry_not_before timestamptz,
    CHECK ((failure_phase='UNKNOWN' AND effect_state='UNKNOWN' AND retry_disposition IN ('REVIEW_REQUIRED','BLOCKED') AND retry_not_before IS NULL)
        OR (failure_phase='BEFORE_TURN_SUBMISSION' AND effect_state='NONE'
            AND (retry_disposition='AUTO_SAFE' AND retry_not_before IS NOT NULL OR retry_disposition='BLOCKED' AND retry_not_before IS NULL)))
);
REVOKE ALL ON control_plane.coordinator_failures FROM PUBLIC,control_plane_runtime;
GRANT SELECT,INSERT ON control_plane.coordinator_failures TO control_plane_runtime;
-- Каталог координатора наследует только точные квитанции того же сотрудника.
-- REPLACE сохраняет владельца и пользовательские разрешения действующей функции.
-- +goose StatementBegin
DO $retry$
DECLARE
    receiver constant regprocedure := 'control_plane.runtime_received_result_artifacts(uuid,uuid)'::regprocedure;
    anchor constant text := $anchor$continuation.type='CONTINUES'$anchor$;
    definition text;
BEGIN
    IF (SELECT encode(sha256(convert_to(prosrc,'UTF8')),'hex') FROM pg_proc WHERE oid=receiver) IS DISTINCT FROM '5ea7c9169332a39f73b1cfaedfea03014b781849f7fe787682f6eaa49c8a6640' THEN
        RAISE EXCEPTION 'coordinator result history predecessor changed';
    END IF;
    definition := pg_get_functiondef(receiver);
    IF (length(definition)-length(replace(definition,anchor,'')))/length(anchor) <> 1 THEN
        RAISE EXCEPTION 'coordinator result history anchor changed';
    END IF;
    EXECUTE replace(definition,anchor,$next$(continuation.type='CONTINUES' OR (
          continuation.type='RETRY_OF' AND EXISTS (
            SELECT 1 FROM control_plane.coordinator_failures failure
            JOIN control_plane.run_nodes prior ON prior.id=failure.node_id
            JOIN control_plane.run_nodes fresh ON fresh.parent_node_id=prior.id
              AND fresh.id=continuation.target_node_id AND fresh.organization_id=p_tenant
              AND fresh.root_run_id=prior.root_run_id AND fresh.run_id=prior.run_id AND fresh.agent_id=prior.agent_id
              AND fresh.attempt=prior.attempt+1 AND fresh.workflow_step_key='workflow.coordinator.continue.'||fresh.attempt::text
            WHERE prior.id=continuation.source_node_id AND prior.organization_id=p_tenant
              AND prior.root_run_id=prior.run_id AND prior.state='FAILED'
              AND prior.workflow_step_key='workflow.coordinator.continue.'||prior.attempt::text
              AND failure.retry_disposition IN ('REVIEW_REQUIRED','AUTO_SAFE')
          )
        ))$next$);
END $retry$;
-- +goose StatementEnd

-- Обе ссылки coordinator_failures ведут к уже учтённым узлам проекта.
-- Проверяем итоговый граф до смены функции. Покрытие удаления, владелец,
-- права на вызов и проверка отложенных внешних ключей должны сохраниться.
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
    IF encode(sha256(convert_to(original,'UTF8')),'hex') <> '5ec3c4f34a242f5e5b9c788e7df0087dc0b0af44cec22e7d0cfec2649bd524e8' THEN
        RAISE EXCEPTION 'Unexpected project purge predecessor';
    END IF;
    repaired := replace(replace(original,
        'IF v_nodes <> 164 OR v_node_fingerprint <> ''279cf4d5fc08b4e897428cf1eab3422b'' THEN',
        'IF v_nodes <> 165 OR v_node_fingerprint <> ''5935d333f08d6dfc44e3b22a391cb0df'' THEN'),
        'IF v_edges <> 414 OR v_edge_fingerprint <> ''d7cdf7dfcb05b85e8028973d47145173'' THEN',
        'IF v_edges <> 416 OR v_edge_fingerprint <> ''1c8bf2129c72c5b4c587c15aef10a5c4'' THEN');
    EXECUTE 'DO $verify$ DECLARE v_nodes integer; v_node_fingerprint text; v_edges integer; v_edge_fingerprint text; BEGIN '
            || substr(repaired, position('    WITH RECURSIVE nodes(relation_id) AS (' IN repaired),
            position('    v_transaction_id := pg_current_xact_id();' IN repaired)-position('    WITH RECURSIVE nodes(relation_id) AS (' IN repaired))
            || 'END $verify$';
    EXECUTE replace(definition,original,repaired);
    IF NOT EXISTS (SELECT 1 FROM pg_proc p WHERE p.oid=target AND to_jsonb(p)-'prosrc'=attributes AND p.prosrc=repaired) THEN
        RAISE EXCEPTION 'Coordinator retry purge replacement mismatch';
    END IF;
END $graph$;
-- +goose StatementEnd
RESET ROLE;

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
    RAISE EXCEPTION 'Coordinator retry migration is forward-only';
END $$;
-- +goose StatementEnd
