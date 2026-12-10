-- name: model_input_snapshot_expire :exec
WITH expired AS (
    SELECT organization_id, runtime_revision_id, request_ref, part_index
    FROM control_plane.model_input_snapshot_parts
    WHERE expires_at <= clock_timestamp()
    ORDER BY expires_at
    FOR UPDATE SKIP LOCKED LIMIT 64
)
DELETE FROM control_plane.model_input_snapshot_parts p USING expired e
WHERE (p.organization_id, p.runtime_revision_id, p.request_ref, p.part_index) =
      (e.organization_id, e.runtime_revision_id, e.request_ref, e.part_index);
