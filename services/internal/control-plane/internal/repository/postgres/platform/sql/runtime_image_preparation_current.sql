-- name: runtime_image_preparation_current :one
SELECT ref, execution_attempt, execution_generation, attempt, state, work, deadline_at,
       workload_instance, fence_sha256, claim_expires_at, updated_at
FROM control_plane.runtime_image_preparations
WHERE organization_id = @organization_id::uuid AND node_id = @node_id::uuid
  AND (state = 'OPEN' OR execution_generation = @execution_generation)
ORDER BY (state = 'OPEN') DESC, attempt DESC, (state <> 'SUSPENDED') DESC, updated_at DESC, ref
LIMIT 1
FOR UPDATE;
