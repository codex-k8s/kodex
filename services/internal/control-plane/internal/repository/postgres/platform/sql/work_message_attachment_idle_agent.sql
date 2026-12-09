-- name: work_message_attachment_idle_agent :one
SELECT agent.id::text, 'platform.artifact.manage'=ANY(agent.capabilities)
FROM control_plane.agents agent
JOIN control_plane.sessions session ON session.organization_id=agent.organization_id
  AND session.project_id=agent.project_id AND session.target_type='AGENT' AND session.target_ref=agent.ref
WHERE session.organization_id=@organization_id::uuid AND session.project_id=@project_id::uuid
  AND session.id=@session_id::uuid AND session.state='ACTIVE' AND agent.enabled AND agent.state<>'ARCHIVED';
