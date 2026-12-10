-- name: work_message_attachment_agent :one
SELECT agent.id::text, ('platform.artifact.manage'=ANY(agent.capabilities)
       AND (COALESCE(revision.safe_snapshot->'capabilities', '[]'::jsonb) ? 'platform.artifact.manage'
         OR (
           -- Допуск к вложению сообщения сохраняет закрытый список инструментов продолжения.
           run.work_message_pump AND run.target_type='WORKFLOW' AND run.id=run.root_run_id
           AND run.session_id=session.id AND session.target_type='WORKFLOW' AND session.target_ref=run.target_ref
           AND node.run_id=run.id AND node.type='AGENT_EXECUTION' AND node.workflow_step_key=''
           AND revision.safe_snapshot->'workMessagePump'='true'::jsonb
           AND COALESCE(revision.safe_snapshot#>'{promptAuthority,agent}', '[]'::jsonb) ? 'platform.artifact.manage'
           AND COALESCE(revision.safe_snapshot#>'{promptAuthority,user}', '[]'::jsonb) ? 'platform.artifact.manage'
           AND EXISTS (
             SELECT FROM control_plane.session_storage storage
             WHERE storage.session_id=session.id AND storage.organization_id=session.organization_id AND storage.state='LIVE'
               AND storage.native_writer_lease_ref=lease.ref AND storage.native_writer_revision_id=revision.id
           )
           AND EXISTS (
             SELECT FROM control_plane.workflow_versions version
             JOIN control_plane.workflows workflow ON workflow.id=version.workflow_id
               AND workflow.organization_id=version.organization_id AND workflow.project_id=run.project_id
             WHERE version.id=run.workflow_version_id AND version.organization_id=run.organization_id
               AND workflow.ref=run.target_ref AND workflow.state='PUBLISHED'
               AND workflow.published_version=version.version_number AND workflow.coordinator_agent_id=agent.id
               AND version.spec->>'CoordinatorAgentRef'=agent.ref
               AND COALESCE(version.spec->>'ExecutionMode','') IN ('','MANAGER_DRIVEN')
           )
         ))) AS allowed
FROM control_plane.runtime_leases lease
JOIN control_plane.runs run ON run.id=lease.run_id AND run.organization_id=lease.organization_id
JOIN control_plane.run_nodes node ON node.id=lease.node_id AND node.organization_id=lease.organization_id
JOIN control_plane.session_turns turn ON turn.id=node.turn_id AND turn.organization_id=lease.organization_id
JOIN control_plane.sessions session ON session.id=turn.session_id AND session.organization_id=lease.organization_id
JOIN control_plane.agents agent ON agent.id=node.agent_id AND agent.organization_id=lease.organization_id
JOIN control_plane.runtime_revisions revision ON revision.id=lease.runtime_revision_id AND revision.organization_id=lease.organization_id
  AND revision.agent_id=agent.id AND revision.session_id=session.id AND revision.generation=lease.generation
WHERE lease.organization_id=@organization_id::uuid AND run.project_id=@project_id::uuid
  AND session.id=@session_id::uuid AND session.state='ACTIVE'
  AND (@run_ref::text='' OR run.ref=@run_ref)
  AND (NULLIF(@lease_id, '')::uuid IS NULL OR lease.id=NULLIF(@lease_id, '')::uuid)
  AND agent.enabled AND agent.state<>'ARCHIVED' AND lease.state='CLAIMED' AND lease.expires_at>clock_timestamp()
  AND control_plane.runtime_execution_before_deadline(lease.organization_id,lease.run_id)
ORDER BY lease.generation DESC, lease.ref DESC
LIMIT 1
