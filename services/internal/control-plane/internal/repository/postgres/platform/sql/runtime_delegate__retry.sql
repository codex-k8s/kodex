-- name: runtime_delegate__retry :one
-- Родитель и корень уже заблокированы. Принимается только поручение,
-- чей результат был доставлен непосредственно в данное продолжение.
SELECT child.id::text, child.task, child.input, child.attempt+1, callback.source_node_id::text
FROM control_plane.runs child
JOIN control_plane.runs root ON root.id=child.root_run_id AND root.id=child.parent_run_id
  AND root.root_run_id=root.id AND root.organization_id=child.organization_id
  AND root.project_id=child.project_id AND root.initiated_by=child.initiated_by
  AND root.workflow_version_id IS NULL AND root.target_type='AGENT' AND root.state='RUNNING'
JOIN control_plane.callback_receipts receipt ON receipt.child_run_id=child.id
  AND receipt.result_snapshot->>'state'='FAILED'
  AND receipt.result_snapshot->>'resultSummary'='i18n:CHILD_AGENT_FAILED_RETRYABLE'
JOIN control_plane.run_edges callback ON callback.id=receipt.callback_edge_id AND callback.type='CALLBACK_TO'
  AND callback.organization_id=root.organization_id AND callback.root_run_id=root.id
JOIN control_plane.run_edges follow ON follow.source_node_id=callback.target_node_id
  AND follow.type='CONTINUES' AND follow.target_node_id=@parent_node_id::uuid
  AND follow.root_run_id=root.id AND follow.organization_id=root.organization_id
WHERE child.organization_id=@organization_id::uuid AND child.ref=@child_ref
  AND child.source='AGENT_DELEGATION' AND child.target_ref=@agent_ref AND child.state='FAILED'
  AND root.id=@parent_run_id::uuid AND child.workflow_version_id IS NULL
  AND NOT EXISTS (SELECT 1 FROM control_plane.runs retried WHERE retried.retry_of_run_id=child.id)
FOR UPDATE OF child
