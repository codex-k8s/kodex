-- name: task_message_session :exec
INSERT INTO control_plane.sessions(ref, organization_id, project_id, target_type, target_ref,
                                   provider_account_id, state, created_by)
SELECT 'ses_task_message_fixture', agent.organization_id, agent.project_id, 'AGENT', agent.ref,
       provider.id, 'ACTIVE', agent.created_by
FROM control_plane.agents agent
JOIN control_plane.provider_accounts provider ON provider.organization_id = agent.organization_id
WHERE agent.ref = $1 LIMIT 1;
