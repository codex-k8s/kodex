-- name: runtime_image_preparation_renew :exec
UPDATE control_plane.runtime_image_preparations
SET workload_instance = @workload_instance, fence_sha256 = @fence_sha256,
    claim_expires_at = @claim_expires_at, updated_at = clock_timestamp()
WHERE organization_id = @organization_id::uuid AND node_id = @node_id::uuid
  AND ref = @ref AND state = 'OPEN' AND deadline_at > clock_timestamp();
