-- name: runtime_scanner_lock_preparation :one
SELECT node.ref, pending.claim_expires_at
FROM control_plane.run_nodes node
JOIN control_plane.runtime_image_preparations pending
  ON pending.organization_id = node.organization_id AND pending.node_id = node.id
 AND pending.execution_attempt = node.attempt
WHERE pending.ref = $1 AND node.ref = $2 AND pending.state = 'OPEN' AND node.state = 'QUEUED'
FOR UPDATE OF node;
