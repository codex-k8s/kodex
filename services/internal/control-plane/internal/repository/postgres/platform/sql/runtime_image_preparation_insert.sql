-- name: runtime_image_preparation_insert :exec
INSERT INTO control_plane.runtime_image_preparations
  (ref, organization_id, node_id, execution_attempt, execution_generation, attempt, state, work, deadline_at,
   workload_instance, fence_sha256, claim_expires_at)
VALUES (@ref, @organization_id::uuid, @node_id::uuid, @execution_attempt, @execution_generation, @attempt,
        'OPEN', @work::jsonb, @deadline_at, @workload_instance, @fence_sha256, @claim_expires_at);
