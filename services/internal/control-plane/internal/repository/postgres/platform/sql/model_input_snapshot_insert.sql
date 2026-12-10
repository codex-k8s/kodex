-- name: model_input_snapshot_insert :one
WITH existing_manifest AS (
    SELECT part_count, phase, request_kind, capture_status, occurred_at, content_sha256, total_bytes
    FROM control_plane.model_input_snapshot_parts
    WHERE organization_id = @organization_id::uuid AND runtime_revision_id = @revision_id::uuid
      AND request_ref = @request_ref AND part_index = 0
), inserted AS (
    INSERT INTO control_plane.model_input_snapshot_parts (organization_id, run_id, runtime_revision_id,
        request_ref, part_index, part_count, phase, request_kind, capture_status, occurred_at,
        expires_at, content_sha256, total_bytes, content)
    SELECT @organization_id::uuid, @run_id::uuid, @revision_id::uuid, @request_ref, @part_index, @part_count,
           @phase, @request_kind, @capture_status, @occurred_at::timestamptz,
           @occurred_at::timestamptz + interval '7 days', @content_sha256, @total_bytes, @content
    WHERE @part_index = 0 OR EXISTS (
        SELECT 1 FROM existing_manifest m WHERE m.part_count = @part_count AND m.phase = @phase
          AND m.request_kind = @request_kind AND m.capture_status = @capture_status
          AND m.occurred_at = @occurred_at::timestamptz AND m.content_sha256 = @content_sha256
          AND m.total_bytes = @total_bytes
    )
    ON CONFLICT DO NOTHING RETURNING 1
)
SELECT EXISTS(SELECT 1 FROM inserted) OR EXISTS (
    SELECT 1 FROM control_plane.model_input_snapshot_parts p
    WHERE p.organization_id = @organization_id::uuid AND p.runtime_revision_id = @revision_id::uuid
      AND p.run_id = @run_id::uuid AND p.request_ref = @request_ref AND p.part_index = @part_index
      AND p.part_count = @part_count AND p.phase = @phase AND p.request_kind = @request_kind
      AND p.capture_status = @capture_status AND p.occurred_at = @occurred_at::timestamptz
      AND p.content_sha256 = @content_sha256 AND p.total_bytes = @total_bytes AND p.content = @content
);
