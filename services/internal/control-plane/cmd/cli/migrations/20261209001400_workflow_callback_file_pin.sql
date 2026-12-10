-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL search_path=public;
SET LOCAL lock_timeout='8s';
SET LOCAL statement_timeout='45s';
SELECT pg_advisory_xact_lock(hashtextextended('kodex.workspace.backup-acl-maintenance.v1',0));

-- При захвате exact версия берётся из квитанции дочернего запуска. Текущая
-- версия карточки файла меняется при удалении и восстановлении того же тела.
-- При чтении уже замороженного каталога версия остаётся частью exact pin.
-- +goose StatementBegin
DO $callback_pin$
DECLARE
    predicate constant regprocedure := 'control_plane.runtime_file_source_visible_revision(uuid,uuid,uuid,uuid,uuid,text,text,uuid,uuid)'::regprocedure;
    visible_entries constant regclass := 'control_plane.runtime_file_visible_entries'::regclass;
    version_check constant text := $anchor$pin->'version'=to_jsonb(coalesce(pinned.artifact_version,file.version))$anchor$;
    definition text;
BEGIN
    IF (SELECT md5(prosrc) FROM pg_proc WHERE oid=predicate) IS DISTINCT FROM 'a216c69e23af568bc89935cba86ad80e'
       OR md5(pg_get_viewdef(visible_entries)) IS DISTINCT FROM '8cf89cda08cf5cbc7938d6764d302e72' THEN
        RAISE EXCEPTION 'workflow callback file pin predecessor changed';
    END IF;
    definition := pg_get_functiondef(predicate);
    IF (length(definition)-length(replace(definition,version_check,'')))/length(version_check) <> 1 THEN
        RAISE EXCEPTION 'workflow callback file pin version check changed';
    END IF;
    EXECUTE replace(definition,version_check,
        $check$(p_owner_entry IS NULL OR pin->'version'=to_jsonb(pinned.artifact_version))$check$);
END $callback_pin$;
-- +goose StatementEnd

-- Чтение результата координатором сверяет исходную запись каталога в том же
-- предикате. Остальные назначения используют прежнюю проверку с NULL entry.
CREATE OR REPLACE VIEW control_plane.runtime_file_visible_entries WITH (security_invoker=true) AS
SELECT entry.id,entry.ref,entry.catalog_id,entry.artifact_id,entry.artifact_ref,entry.artifact_revision,
    entry.artifact_version,entry.artifact_digest,entry.file_name,entry.media_type,entry.size_bytes,
    entry.purpose,entry.project_ref,entry.run_ref,entry.source,entry.source_ref,entry.source_revision_ref,entry.entry_digest
FROM control_plane.runtime_file_catalog_entries entry
JOIN control_plane.runtime_file_catalogs catalog ON catalog.id=entry.catalog_id AND catalog.frozen
JOIN control_plane.runtime_revisions revision ON revision.ref=catalog.runtime_revision_ref
JOIN control_plane.artifact_history artifact ON artifact.id=entry.artifact_id AND artifact.ref=entry.artifact_ref
  AND artifact.revision=entry.artifact_revision AND artifact.digest=entry.artifact_digest
  AND artifact.size_bytes=entry.size_bytes AND artifact.media_type=entry.media_type AND artifact.source=entry.source
  AND (entry.purpose='SKILL' OR artifact.file_name=entry.file_name)
  AND artifact.scan_state IN ('CLEAN','NOT_SCANNED')
  AND (entry.purpose<>'SKILL' OR artifact.scan_state='CLEAN')
JOIN control_plane.artifact_revision_content content ON content.revision_id=artifact.revision_id
  AND content.digest=entry.artifact_digest AND content.size_bytes=entry.size_bytes
WHERE control_plane.runtime_file_source_visible_revision(catalog.organization_id,catalog.actor_id,catalog.project_id,
    catalog.agent_id,entry.artifact_id,entry.purpose,entry.source_revision_ref,catalog.node_id,
    CASE WHEN entry.purpose='RUN_RESULT' AND control_plane.runtime_file_coordinator(
        catalog.organization_id,catalog.actor_id,catalog.project_id,catalog.agent_id,catalog.node_id)
        AND NOT EXISTS (
            SELECT 1 FROM control_plane.run_nodes execution
            JOIN control_plane.runs root ON root.id=execution.root_run_id AND root.organization_id=execution.organization_id
            JOIN control_plane.workflow_versions workflow ON workflow.id=root.workflow_version_id AND workflow.organization_id=root.organization_id
            WHERE execution.id=catalog.node_id AND execution.organization_id=catalog.organization_id
              AND workflow.spec->>'ExecutionMode'='SERVER_DAG_V1')
        THEN entry.id END)
  AND entry.entry_digest=control_plane.runtime_file_entry_digest(entry)
  AND (entry.purpose<>'SKILL' OR EXISTS (
    SELECT 1 FROM jsonb_array_elements(revision.safe_snapshot #> '{contextSnapshot,skills}') skill
    JOIN control_plane.agent_context_bindings binding
      ON binding.organization_id=catalog.organization_id AND binding.agent_id=catalog.agent_id
      AND binding.ref=skill->>'binding_ref' AND to_jsonb(binding.version)=skill->'binding_version' AND binding.enabled
    WHERE skill->>'bundle_ref'=entry.source_ref AND skill->>'revision_ref'=entry.source_revision_ref));
RESET ROLE;

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
    RAISE EXCEPTION 'workflow callback file pins require a forward-only migration';
END $$;
-- +goose StatementEnd
