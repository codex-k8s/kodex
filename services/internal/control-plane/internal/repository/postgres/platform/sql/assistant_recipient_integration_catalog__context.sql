-- name: assistant_recipient_integration_catalog__context :one
-- Сначала разрешаем неизменяемый контекст точного запуска, затем проверяем текущие права.
WITH run_context AS MATERIALIZED (
    SELECT run.organization_id,run.project_id,run.assistant_context_entity_kind AS kind,
           run.assistant_context_entity_ref AS ref,conversation.project_id AS conversation_project_id,
           revision.safe_snapshot->'assistantContext'->>'entityVersion' AS expected_context_version
    FROM control_plane.runtime_leases lease
    JOIN control_plane.runs run ON run.id=lease.run_id AND run.organization_id=lease.organization_id
    JOIN control_plane.runtime_revisions revision ON revision.id=lease.runtime_revision_id AND revision.organization_id=lease.organization_id
    JOIN control_plane.assistant_conversations conversation ON conversation.session_id=run.session_id AND conversation.organization_id=run.organization_id
    WHERE lease.organization_id=@organization_id::uuid AND lease.ref=@lease_ref
      AND run.assistant_context_entity_kind IN ('AGENT','WORKFLOW')
      AND (@context_kind::text='' OR run.assistant_context_entity_kind=@context_kind)
      AND revision.safe_snapshot->'assistantContext'->>'entityKind'=run.assistant_context_entity_kind
      AND revision.safe_snapshot->'assistantContext'->>'entityRef'=run.assistant_context_entity_ref
      AND COALESCE(revision.safe_snapshot->'assistantContext'->'allowedOperations','[]'::jsonb) ? @required_operation
      AND (conversation.assistant_scope='SYSTEM' OR
           (conversation.assistant_scope='PROJECT' AND conversation.project_id=run.project_id))
)
SELECT recipient.kind,recipient.ref,context.entity_name,context.entity_version,
       project.ref,project.version
FROM run_context
JOIN control_plane.catalog_access_targets recipient ON recipient.organization_id=run_context.organization_id
 AND recipient.kind=run_context.kind AND recipient.ref=run_context.ref
JOIN control_plane.projects project ON project.id=recipient.project_id
 AND project.organization_id=run_context.organization_id AND project.id=run_context.project_id
JOIN LATERAL control_plane.assistant_context_projection_v2(run_context.organization_id,@actor_id::uuid,
 run_context.project_id,run_context.kind,run_context.ref,transaction_timestamp(),run_context.conversation_project_id) context ON true
WHERE project.lifecycle='ACTIVE'
 AND @required_operation=ANY(context.allowed_operations)
 AND run_context.expected_context_version=context.entity_version::text
 AND control_plane.catalog_resource_visible(run_context.organization_id,@actor_id::uuid,
 CASE recipient.kind WHEN 'AGENT' THEN 'agent.view' ELSE 'workflow.view' END,
 recipient.kind,recipient.id,recipient.project_id,recipient.owner_id,recipient.related_ids,transaction_timestamp());
