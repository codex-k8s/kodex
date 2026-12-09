-- name: work_message_lease_session :one
SELECT session.id::text, session.ref
FROM control_plane.runtime_leases lease
JOIN control_plane.run_nodes node ON node.id = lease.node_id AND node.organization_id = lease.organization_id
JOIN control_plane.session_turns turn ON turn.id = node.turn_id AND turn.organization_id = node.organization_id
JOIN control_plane.sessions session ON session.id = turn.session_id AND session.organization_id = turn.organization_id
JOIN control_plane.runs root ON root.id = node.root_run_id AND root.organization_id = lease.organization_id
WHERE lease.id = @lease_id::uuid AND lease.organization_id = @organization_id::uuid
  AND lease.state = 'CLAIMED' AND lease.expires_at > clock_timestamp()
  AND node.type = 'AGENT_EXECUTION' AND node.state = 'RUNNING' AND turn.state = 'RUNNING'
  AND session.state = 'ACTIVE' AND root.state IN ('RUNNING', 'WAITING_HUMAN')
