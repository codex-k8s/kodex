-- name: queries_listauditevents_select_audit_events_organization_id_ref_action :many
SELECT e.ref,
       COALESCE(scope_project.ref, ''),
       actor.ref,
       actor.display_name,
       COALESCE(assistant.name, ''),
       CASE WHEN assistant.id IS NULL THEN 'CONTROL_CENTER' ELSE 'SYSTEM_ASSISTANT' END,
       e.action,
       e.resource_kind,
       e.resource_ref,
       COALESCE(resource_project.name,
                resource_agent.name,
                resource_workflow.name,
                resource_run.title,
                resource_gate.title,
                resource_artifact.file_name,
                resource_schedule.name,
                resource_connection.name,
                resource_subject.display_name,
                e.safe_summary),
       e.outcome,
       e.safe_summary,
       e.correlation_ref,
       e.occurred_at
FROM control_plane.audit_events e
LEFT JOIN control_plane.projects scope_project ON scope_project.id = e.project_id
JOIN control_plane.subjects actor ON actor.id = e.actor_id
LEFT JOIN control_plane.agents assistant ON assistant.id = e.assistant_agent_id
LEFT JOIN control_plane.projects resource_project ON e.resource_kind = 'PROJECT' AND resource_project.organization_id = e.organization_id AND resource_project.ref = e.resource_ref
LEFT JOIN control_plane.agents resource_agent ON e.resource_kind IN ('AGENT', 'SYSTEM_ASSISTANT') AND resource_agent.organization_id = e.organization_id AND (resource_agent.ref = e.resource_ref OR resource_agent.system_key = e.resource_ref)
LEFT JOIN control_plane.workflows resource_workflow ON e.resource_kind = 'WORKFLOW' AND resource_workflow.organization_id = e.organization_id AND resource_workflow.ref = e.resource_ref
LEFT JOIN control_plane.sessions resource_session ON e.resource_kind = 'SESSION' AND resource_session.organization_id = e.organization_id AND resource_session.ref = e.resource_ref
LEFT JOIN control_plane.runs resource_run ON e.resource_kind = 'RUN' AND resource_run.organization_id = e.organization_id AND resource_run.ref = e.resource_ref
LEFT JOIN control_plane.owner_gates resource_gate ON e.resource_kind = 'OWNER_GATE' AND resource_gate.organization_id = e.organization_id AND resource_gate.ref = e.resource_ref
LEFT JOIN control_plane.artifacts resource_artifact ON e.resource_kind = 'ARTIFACT' AND resource_artifact.organization_id = e.organization_id AND resource_artifact.ref = e.resource_ref
LEFT JOIN control_plane.schedules resource_schedule ON e.resource_kind = 'SCHEDULE' AND resource_schedule.organization_id = e.organization_id AND resource_schedule.ref = e.resource_ref
LEFT JOIN control_plane.integration_connections resource_connection ON e.resource_kind = 'INTEGRATION_CONNECTION' AND resource_connection.organization_id = e.organization_id AND resource_connection.ref = e.resource_ref
LEFT JOIN control_plane.memberships resource_membership ON e.resource_kind IN ('MEMBERSHIP', 'PLATFORM_MEMBERSHIP') AND resource_membership.organization_id = e.organization_id AND resource_membership.ref = e.resource_ref
LEFT JOIN control_plane.subjects resource_subject ON resource_subject.id = resource_membership.subject_id
WHERE e.organization_id = $1::uuid
  AND CASE e.resource_kind
        WHEN 'RUN' THEN control_plane.private_chat_allowed(e.organization_id,$8::uuid,'RUN',resource_run.id)
        WHEN 'OWNER_GATE' THEN control_plane.private_chat_allowed(e.organization_id,$8::uuid,'RUN',resource_gate.root_run_id)
        WHEN 'SESSION' THEN control_plane.private_chat_allowed(e.organization_id,$8::uuid,'SESSION',resource_session.id)
        WHEN 'ARTIFACT' THEN control_plane.private_chat_allowed(e.organization_id,$8::uuid,'ARTIFACT',resource_artifact.id)
        -- Набор раскрывает автора и ссылку даже без имени файла. Как при GetAttachmentSet,
        -- до поиска и разбиения на страницы проверяем состояние и каждое вложение.
        WHEN 'ATTACHMENT_SET' THEN EXISTS (
            SELECT FROM control_plane.attachment_sets aset
            WHERE aset.organization_id = e.organization_id AND aset.ref = e.resource_ref
              AND (aset.created_by = $8::uuid OR aset.state = 'FINALIZED')
              AND aset.item_count = (
                  SELECT count(*)
                  FROM control_plane.attachment_set_items item
                  JOIN control_plane.catalog_access_targets target
                    ON target.organization_id = aset.organization_id
                   AND target.kind = 'ARTIFACT' AND target.id = item.artifact_id
                  WHERE item.attachment_set_id = aset.id
                    AND control_plane.catalog_resource_visible(target.organization_id,$8::uuid,'artifact.view',
                        target.kind,target.id,target.project_id,target.owner_id,target.related_ids,transaction_timestamp())
              )
        )
        ELSE true
      END
  AND ($2 = '' OR scope_project.ref = $2)
  AND ($3 = '' OR e.resource_ref = $3)
  AND ($4 = '' OR e.action = $4)
  AND ($5 = '' OR e.outcome = $5)
  AND ($6 = '' OR COALESCE(resource_project.name,
                           resource_agent.name,
                           resource_workflow.name,
                           resource_run.title,
                           resource_gate.title,
                           resource_artifact.file_name,
                           resource_schedule.name,
                           resource_connection.name,
                           resource_subject.display_name,
                           e.safe_summary) ILIKE '%' || $6 || '%')
  AND ($7 IN ('OWNER', 'ADMINISTRATOR', 'AUDITOR')
       OR EXISTS(SELECT 1
                 FROM control_plane.memberships membership
                 WHERE membership.project_id = e.project_id
                   AND membership.subject_id = $8::uuid
                   AND membership.active
                   AND 'VIEW_AUDIT' = ANY(membership.permissions)))
  AND (NOT $9::boolean
       OR NOT (e.resource_kind IN ('RUNTIME_LEASE', 'RUNTIME_CLAIM', 'RUN_NODE', 'RUN_TOOL_CALL', 'RUNTIME_REVISION', 'SCHEDULE_OCCURRENCE')
               OR e.action IN ('controlplane.report_warm_runtime',
                               'controlplane.reconcile_warm_specification',
                               'system_assistant.provider_policy_reconciled',
                               'system_assistant.core_prompt_upgraded')))
  AND ($10::timestamptz IS NULL
       OR e.occurred_at < $10::timestamptz
       OR (e.occurred_at = $10::timestamptz AND e.ref > $11))
ORDER BY e.occurred_at DESC, e.ref
LIMIT $12
