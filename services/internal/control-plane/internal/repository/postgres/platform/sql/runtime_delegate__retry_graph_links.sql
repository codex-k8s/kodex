-- name: runtime_delegate__retry_graph_links :many
-- Допускаем чтение исторической пары лишь с квитанцией, которую получил
-- предыдущий ход того же координатора. Право на новый запуск проверяется отдельно.
SELECT edge.ref,prior.ref,fresh.ref,failed.ref,retry.ref
FROM control_plane.runs root
JOIN control_plane.runs prior ON prior.organization_id=root.organization_id
    AND prior.root_run_id=root.id AND prior.parent_run_id=root.id AND prior.project_id=root.project_id
    AND prior.initiated_by=root.initiated_by AND prior.source='AGENT_DELEGATION'
    AND prior.target_type='AGENT' AND prior.workflow_version_id IS NULL AND prior.state='FAILED'
JOIN control_plane.runs fresh ON fresh.organization_id=root.organization_id
    AND fresh.root_run_id=root.id AND fresh.parent_run_id=root.id AND fresh.project_id=root.project_id
    AND fresh.initiated_by=root.initiated_by AND fresh.source='AGENT_DELEGATION'
    AND fresh.target_type='AGENT' AND fresh.workflow_version_id IS NULL AND fresh.target_ref=prior.target_ref
    AND fresh.retry_of_run_id=prior.id AND fresh.attempt=prior.attempt+1
JOIN control_plane.callback_receipts receipt ON receipt.child_run_id=prior.id
    AND receipt.result_snapshot->>'state'='FAILED'
    AND receipt.result_snapshot->>'resultSummary'='i18n:CHILD_AGENT_FAILED_RETRYABLE'
JOIN control_plane.run_edges callback ON callback.id=receipt.callback_edge_id AND callback.type='CALLBACK_TO'
    AND callback.organization_id=root.organization_id AND callback.root_run_id=root.id
JOIN control_plane.run_nodes failed ON failed.id=callback.source_node_id AND failed.run_id=prior.id
    AND failed.ref=receipt.result_snapshot->>'nodeRef' AND failed.parent_node_id=callback.target_node_id
JOIN control_plane.run_edges edge ON edge.organization_id=root.organization_id AND edge.root_run_id=root.id
    AND edge.source_node_id=failed.id AND edge.type='RETRY_OF'
JOIN control_plane.run_nodes retry ON retry.id=edge.target_node_id AND retry.run_id=fresh.id AND retry.agent_id=failed.agent_id
JOIN control_plane.run_nodes coordinator ON coordinator.id=failed.parent_node_id AND coordinator.run_id=root.id
    AND coordinator.type='AGENT_EXECUTION'
JOIN control_plane.run_nodes resumed ON resumed.id=retry.parent_node_id AND resumed.run_id=root.id
    AND resumed.type='AGENT_EXECUTION' AND resumed.agent_id=coordinator.agent_id AND resumed.id<>coordinator.id
JOIN control_plane.run_edges follow ON follow.source_node_id=coordinator.id AND follow.target_node_id=resumed.id
    AND follow.organization_id=root.organization_id AND follow.root_run_id=root.id AND follow.type='CONTINUES'
WHERE root.organization_id=@organization_id::uuid AND root.ref=@root_ref AND root.root_run_id=root.id
    AND root.target_type='AGENT' AND root.workflow_version_id IS NULL;
