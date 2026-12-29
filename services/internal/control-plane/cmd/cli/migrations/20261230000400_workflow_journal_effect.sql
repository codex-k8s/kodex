-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout='8s';
SET LOCAL statement_timeout='45s';

-- Шаг с явным правом записи в тестовый журнал занимает один логический
-- слот. Сохраняем общую проверку узла, попытки, аренды, подключения,
-- разрешения и снимка. У журнала нет требования результата Confluence.
-- +goose StatementBegin
DO $guard$
DECLARE
    source text;
    marker constant text := $s$(invocation.capability_key=invocation.operation AND invocation.resource_kind='CONFLUENCE_SPACE'$s$;
    journal constant text := $s$(connection.definition_key='synthetic'
                    AND connection.credential_policy='PROJECT_SHARED'
                    AND invocation.operation='synthetic.journal.write'
                    AND invocation.capability_key=invocation.operation
                    AND invocation.resource_kind='SYNTHETIC_JOURNAL'
                    AND invocation.approval_policy='HUMAN_EACH_EFFECT'
                    AND step.value->'RequiredCapabilityKeys' @> jsonb_build_array(invocation.operation)
                    AND v_record->>'resultKey'=invocation.operation)
                    OR $s$;
BEGIN
    SELECT pg_get_functiondef(oid) INTO STRICT source
    FROM pg_proc WHERE oid='control_plane.guard_workflow_effect_records()'::regprocedure
        AND md5(prosrc)='566a4f89d330751259ca8b111fcb8e99';
    IF (length(source)-length(replace(source,marker,'')))/length(marker)<>1 THEN
        RAISE EXCEPTION 'Workflow journal effect predecessor changed';
    END IF;
    EXECUTE replace(source,marker,journal || marker);
END $guard$;
-- +goose StatementEnd

RESET ROLE;

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN RAISE EXCEPTION 'Workflow journal effect migration is forward-only'; END $$;
-- +goose StatementEnd
