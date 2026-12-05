-- name: runtime_image_preparation_current :one
SELECT ref, execution_attempt, execution_generation, attempt, state, work, deadline_at,
       workload_instance, fence_sha256, COALESCE(claim_expires_at, '-infinity'::timestamptz)
FROM control_plane.runtime_image_preparations
WHERE organization_id = @organization_id::uuid AND node_id = @node_id::uuid
  AND (state = 'OPEN' OR execution_generation = @execution_generation)
ORDER BY (state = 'OPEN') DESC, attempt DESC
LIMIT 1
FOR UPDATE;
