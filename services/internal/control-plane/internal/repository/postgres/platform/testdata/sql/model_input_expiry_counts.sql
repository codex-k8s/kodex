-- name: model_input_expiry_counts :one
SELECT count(*) FILTER (WHERE part.request_ref = $2),
       count(*) FILTER (WHERE part.request_ref = $3)
FROM control_plane.model_input_snapshot_parts part
JOIN control_plane.runs run ON run.id = part.run_id AND run.organization_id = part.organization_id
WHERE run.ref = $1;
