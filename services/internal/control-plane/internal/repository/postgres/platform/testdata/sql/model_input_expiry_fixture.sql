-- name: model_input_expiry_fixture :exec
INSERT INTO control_plane.model_input_snapshot_parts (
    organization_id, run_id, runtime_revision_id, request_ref, part_index,
    part_count, phase, request_kind, capture_status, occurred_at, expires_at,
    content_sha256, total_bytes, content
)
SELECT part.organization_id, part.run_id, part.runtime_revision_id, $3, part.part_index,
       part.part_count, part.phase, part.request_kind, part.capture_status,
       part.occurred_at - interval '8 days', part.expires_at - interval '8 days',
       part.content_sha256, part.total_bytes, part.content
FROM control_plane.model_input_snapshot_parts part
JOIN control_plane.runs run ON run.id = part.run_id AND run.organization_id = part.organization_id
WHERE run.ref = $1 AND part.request_ref = $2;
