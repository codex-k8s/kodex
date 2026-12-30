-- name: coordinator_retry__proof :one
SELECT EXISTS (
 SELECT 1 FROM control_plane.runs root
 JOIN control_plane.workflow_versions version ON version.id=root.workflow_version_id AND version.organization_id=root.organization_id
 JOIN control_plane.run_edges edge ON edge.root_run_id=root.id AND edge.organization_id=root.organization_id
 JOIN control_plane.run_nodes prior ON prior.id=edge.source_node_id AND prior.root_run_id=root.id AND prior.run_id=root.id
 JOIN control_plane.run_nodes fresh ON fresh.id=edge.target_node_id AND fresh.root_run_id=root.id AND fresh.run_id=root.id
 JOIN control_plane.agents agent ON agent.id=prior.agent_id AND agent.id=fresh.agent_id AND agent.organization_id=root.organization_id
 JOIN control_plane.coordinator_failures failure ON failure.node_id=prior.id
 JOIN control_plane.runtime_leases lease ON lease.id=failure.lease_id AND lease.node_id=prior.id AND lease.state='COMPLETED'
 JOIN control_plane.session_turns origin ON origin.id=prior.turn_id AND origin.session_id=root.session_id AND origin.run_id=root.id
 JOIN control_plane.session_turns next ON next.id=fresh.turn_id AND next.session_id=root.session_id AND next.run_id=root.id
 WHERE root.organization_id=@organization_id::uuid AND root.ref=@root_ref AND root.id=root.root_run_id
   AND root.target_type='WORKFLOW' AND root.source='CONTROL_CENTER' AND edge.ref=@edge_ref AND edge.type='RETRY_OF'
   AND prior.ref=@source AND fresh.ref=@target AND fresh.parent_node_id=prior.id
   AND failure.retry_disposition IN ('REVIEW_REQUIRED','AUTO_SAFE')
   AND prior.state='FAILED' AND prior.type='AGENT_EXECUTION' AND fresh.type='AGENT_EXECUTION'
   AND prior.workflow_step_key='workflow.coordinator.continue.'||prior.attempt::text
   AND fresh.workflow_step_key='workflow.coordinator.continue.'||fresh.attempt::text
   AND fresh.attempt=prior.attempt+1 AND next.turn_number=origin.turn_number+1
   AND next.actor_kind='AGENT' AND next.actor_ref=agent.ref AND origin.actor_kind='AGENT' AND origin.actor_ref=agent.ref
   AND version.spec->>'CoordinatorAgentRef'=agent.ref AND COALESCE(version.spec->>'ExecutionMode','') IN ('','MANAGER_DRIVEN')
);
