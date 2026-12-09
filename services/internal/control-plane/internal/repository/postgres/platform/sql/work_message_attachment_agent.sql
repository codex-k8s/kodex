-- name: work_message_attachment_agent :one
SELECT agent.id::text, ('platform.artifact.manage'=ANY(agent.capabilities)
       AND COALESCE(revision.safe_snapshot->'capabilities', '[]'::jsonb) ? 'platform.artifact.manage') AS allowed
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
