-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout='8s';
SET LOCAL statement_timeout='45s';

-- Разрешён только явно опубликованный провайдер шага. Две записи занимают
-- различные слоты (ключ результата, операция). Публикация ветки сама по себе
-- не даёт доказательства предложения. Старые правила PDLC и SSH сохраняются.
-- +goose StatementBegin
DO $git$
DECLARE
    f record;
    source text;
    signature jsonb;
    slot constant text := $slot$
                    OR (COALESCE(version.spec->>'ResultEvidenceProfile','')<>'GITHUB_PDLC_V1'
                        AND requirement.value->>'Kind'='PULL_REQUEST'
                        AND requirement.value->>'Key'=v_record->>'resultKey'
                        AND invocation.operation=invocation.capability_key
                        AND step.value->'RequiredCapabilityKeys' @> jsonb_build_array(invocation.operation)
                        AND (
                            (connection.definition_key='github' AND invocation.resource_kind='GITHUB_SCOPE'
                                AND invocation.operation IN ('github.git.push','github.git.propose')
                                AND invocation.risk='WRITE'
                                AND step.value->'RequiredCapabilityKeys' ? 'github.git.propose'
                                AND NOT (step.value->'RequiredCapabilityKeys' ? 'gitlab.git.propose')
                                AND requirement.value->>'Repository'=control_plane.workflow_github_repository(invocation.resource_scope,invocation.bounded_input))
                            OR (connection.definition_key='gitlab' AND invocation.resource_kind='GITLAB_SCOPE'
                                AND invocation.operation IN ('gitlab.git.push','gitlab.git.propose')
                                AND invocation.risk='SENSITIVE'
                                AND step.value->'RequiredCapabilityKeys' ? 'gitlab.git.propose'
                                AND NOT (step.value->'RequiredCapabilityKeys' ? 'github.git.propose')
                                AND requirement.value->>'Repository'=invocation.bounded_input->>'project_path')
                        ))
$slot$;
    original_kind constant text := $kind$invocation.resource_kind IN('GITHUB_REPOSITORY','GITHUB_SCOPE')$kind$;
    gitlab_kind constant text := $kind$(invocation.resource_kind='GITLAB_SCOPE' AND invocation.operation='gitlab.git.propose'
        AND invocation.operation=invocation.capability_key AND invocation.risk='SENSITIVE')$kind$;
BEGIN
    FOR f IN SELECT * FROM (VALUES
        ('control_plane.guard_workflow_effect_records()'::regprocedure,
            '1f60f965c530106e6d35587187d4eaaa14dff0abc9ddde75f7f54d64ae2c8399'),
        ('control_plane.workflow_receipt_effect_proof(uuid,uuid,uuid,uuid,uuid,text)'::regprocedure,
            '4e9babf98a1fdec5f00545fbe98ac677dc6b0d6c17afa89062fac6dca0fa8101'),
        ('control_plane.workflow_receipt_lineage_proof(uuid,uuid,uuid,uuid,uuid,text)'::regprocedure,
            '1fdca2859de4cd4510459036bc594aceaae56e3937ec09688419fc599b678885')
    ) AS pins(id, prior)
    LOOP
        SELECT pg_get_functiondef(p.oid), to_jsonb(p)-ARRAY['prosrc','prosqlbody']
          INTO STRICT source,signature
          FROM pg_proc p
         WHERE p.oid=f.id AND encode(sha256(convert_to(p.prosrc,'UTF8')),'hex')=f.prior;
        IF f.id='control_plane.guard_workflow_effect_records()'::regprocedure THEN
            source:=replace(source,$old$AND invocation.risk='WRITE'$old$,
                $new$AND (invocation.risk='WRITE' OR (invocation.risk='SENSITIVE' AND invocation.operation IN ('gitlab.git.push','gitlab.git.propose')))$new$);
            source:=replace(source,'OR ((requirement.value',slot||'                    OR ((requirement.value');
            IF strpos(source,slot)=0 THEN
                RAISE EXCEPTION 'Git workflow intent predecessor changed';
            END IF;
        ELSE
            -- Обе функции разрешают только подтверждённое предложение GitLab.
            -- Полномочия текущей попытки и связь с исходной записью остаются обязательными.
            source:=replace(source,original_kind||' OR (invocation.resource_kind=',
                original_kind||' OR '||gitlab_kind||' OR (invocation.resource_kind=');
            source:=replace(source,$old$connection.definition_key='github' AND $old$||original_kind,
                $new$connection.definition_key='gitlab' AND $new$||gitlab_kind||
                $new$) OR (connection.definition_key='github' AND $new$||original_kind);
            IF (length(source)-length(replace(source,gitlab_kind,'')))/length(gitlab_kind)<>2 THEN
                RAISE EXCEPTION 'Git workflow receipt predecessor changed';
            END IF;
        END IF;
        EXECUTE source;
        IF signature IS DISTINCT FROM
            (SELECT to_jsonb(p)-ARRAY['prosrc','prosqlbody'] FROM pg_proc p WHERE oid=f.id) THEN
            RAISE EXCEPTION 'Git workflow function metadata changed';
        END IF;
    END LOOP;
END $git$;
-- +goose StatementEnd
RESET ROLE;

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN RAISE EXCEPTION 'Git workflow migration is forward only'; END $$;
-- +goose StatementEnd
