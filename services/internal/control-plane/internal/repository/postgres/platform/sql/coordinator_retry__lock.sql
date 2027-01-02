-- name: coordinator_retry__lock :one
SELECT root.id::text FROM control_plane.runs root
JOIN control_plane.run_nodes node ON node.root_run_id=root.id AND node.run_id=root.id AND node.organization_id=root.organization_id
WHERE root.ref=@run_ref AND root.organization_id=@organization_id::uuid AND root.initiated_by=@actor_id::uuid
  AND root.root_run_id=root.id AND node.ref=@node_ref
FOR UPDATE OF root,node;
