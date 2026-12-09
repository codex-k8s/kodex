-- +goose Up
SET LOCAL ROLE control_plane_owner;

-- Ту же идентичность цели вычисляет владелец допуска. Полный текст в digest
-- исходного эффекта сравнивается отдельно от стабильного ключа цели.
-- +goose StatementBegin
CREATE FUNCTION control_plane.workflow_confluence_effect_slot(
    p_step jsonb, p_definition text, p_operation text, p_policy text, p_scope jsonb, p_input jsonb
) RETURNS text
LANGUAGE sql IMMUTABLE SECURITY INVOKER SET search_path=pg_catalog AS $slot$
    SELECT 'cf-' || left(encode(sha256(string_agg(convert_to(value,'UTF8'),decode('00','hex') ORDER BY ord)),'hex'),40)
    FROM unnest(CASE p_operation
        WHEN 'confluence.page.create' THEN ARRAY[
            p_operation,COALESCE(NULLIF(p_input->>'space_key',''),NULLIF(p_scope->>'space_key','')),
            COALESCE(p_input->>'parent_id',''),NULLIF(p_input->>'title','')]
        WHEN 'confluence.page.update' THEN ARRAY[
            p_operation,NULLIF(p_input->>'page_id',''),NULLIF(p_input->>'expected_version','')]
        WHEN 'confluence.page.comment.create' THEN ARRAY[p_operation,NULLIF(p_input->>'page_id','')]
        WHEN 'confluence.page.comment.inline.create' THEN ARRAY[
            p_operation,NULLIF(p_input->>'page_id',''),NULLIF(p_input->>'expected_version',''),NULLIF(p_input->>'original_selection','')]
        WHEN 'confluence.page.comment.reply' THEN ARRAY[
            p_operation,NULLIF(p_input->>'page_id',''),NULLIF(p_input->>'parent_comment_id',''),
            CASE WHEN p_input->>'location' IN ('inline','footer') THEN p_input->>'location' END]
    END) WITH ORDINALITY AS target(value,ord)
    WHERE p_definition='confluence-server-dc' AND p_policy='HUMAN_EACH_EFFECT'
        AND (p_step->'RequiredCapabilityKeys') ? p_operation
    HAVING count(*)>0 AND count(value)=count(*);
$slot$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION control_plane.workflow_confluence_effect_slot(jsonb,text,text,text,jsonb,jsonb) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION control_plane.workflow_confluence_effect_slot(jsonb,text,text,text,jsonb,jsonb) TO control_plane_runtime;

-- Сохраняет исторические ограничения origin и журналов. Новая ветвь допускает
-- только явно объявленную запись штатного пакета с пооперационным подтверждением.
-- +goose StatementBegin
DO $guard$
DECLARE
    source text;
    requirement_join constant text := $s$CROSS JOIN LATERAL jsonb_array_elements(step.value->'ResultRequirements') requirement(value)$s$;
    slot_prefix constant text := $s$AND (requirement.value->>'Key'=v_record->>'resultKey'$s$;
    origin_pin constant text := $s$AND EXISTS (SELECT 1 FROM jsonb_array_elements(COALESCE(revision.safe_snapshot->'integrationGrants'$s$;
    legacy_slot text;
    body_end integer;
    body_start integer;
    personal_scope constant text := $s$AND pin.resource_permission_profile='GITHUB_SCOPED_RESOURCE_V1' AND invocation.resource_kind='GITHUB_SCOPE'$s$;
BEGIN
    SELECT pg_get_functiondef('control_plane.guard_workflow_effect_records()'::regprocedure) INTO STRICT source;
    IF (length(source)-length(replace(source,requirement_join,'')))/length(requirement_join)<>1
        OR (length(source)-length(replace(source,slot_prefix,'')))/length(slot_prefix)<>1 THEN
        RAISE EXCEPTION 'Confluence workflow effect predecessor changed';
    END IF;
    body_start:=strpos(source,slot_prefix);
    body_end:=strpos(substr(source,body_start),origin_pin);
    legacy_slot:=trim(substr(source,body_start+4,body_end-5));
    IF body_end<5 OR strpos(legacy_slot,'workflow_pdlc_intent_valid')=0 THEN
        RAISE EXCEPTION 'Confluence workflow effect binding predecessor changed';
    END IF;
    source:=overlay(source placing
        $s$AND ((invocation.capability_key=invocation.operation AND invocation.resource_kind='CONFLUENCE_SPACE'
                    AND control_plane.workflow_confluence_effect_slot(step.value,connection.definition_key,invocation.operation,
                        invocation.approval_policy,invocation.resource_scope,invocation.bounded_input)=v_record->>'resultKey')
                    OR ($s$ || legacy_slot || E'))\n                '
        from body_start for body_end-1);
    source:=replace(source,requirement_join,
        $s$LEFT JOIN LATERAL jsonb_array_elements(step.value->'ResultRequirements') requirement(value) ON true$s$);
    EXECUTE source;

    SELECT pg_get_functiondef('control_plane.workflow_personal_invocation_ready(uuid)'::regprocedure) INTO STRICT source;
    IF (length(source)-length(replace(source,personal_scope,'')))/length(personal_scope)<>1 THEN
        RAISE EXCEPTION 'Confluence workflow personal readiness predecessor changed';
    END IF;
    EXECUTE replace(source,personal_scope,$s$AND (
        (pin.resource_permission_profile='GITHUB_SCOPED_RESOURCE_V1' AND invocation.resource_kind='GITHUB_SCOPE')
        OR (connection.definition_key='confluence-server-dc' AND invocation.resource_kind='CONFLUENCE_SPACE'
            AND invocation.approval_policy='HUMAN_EACH_EFFECT' AND invocation.capability_key=invocation.operation
            AND ((pin.resource_permission_profile='CONFLUENCE_SERVER_PAGE_UPDATE_V1' AND invocation.operation='confluence.page.update')
                OR (pin.resource_permission_profile='CONFLUENCE_SERVER_CONTENT_CREATE_V1' AND invocation.operation IN
                    ('confluence.page.create','confluence.page.comment.create','confluence.page.comment.inline.create','confluence.page.comment.reply')))))$s$);
END $guard$;
-- +goose StatementEnd

RESET ROLE;

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN RAISE EXCEPTION 'Confluence workflow effect migration is forward-only'; END $$;
-- +goose StatementEnd
