-- name: runtime_image_preparation_close :exec
UPDATE control_plane.runtime_image_preparations
SET state = @state, observed = @observed::jsonb, workload_instance = '',
    fence_sha256 = '', claim_expires_at = NULL, updated_at = clock_timestamp()
WHERE organization_id = @organization_id::uuid AND node_id = @node_id::uuid
  AND ref = @ref AND state = 'OPEN'
  AND (@state <> 'HANDOFF' OR (deadline_at > clock_timestamp() AND claim_expires_at > clock_timestamp()));
