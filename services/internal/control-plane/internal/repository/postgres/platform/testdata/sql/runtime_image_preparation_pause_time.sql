-- name: runtime_image_preparation_pause_time :exec
UPDATE control_plane.runtime_image_preparations
SET deadline_at = to_timestamp($2::bigint),
    updated_at = to_timestamp($2::bigint) - INTERVAL '65 seconds',
    work = $3::jsonb
WHERE ref = $1 AND state = 'SUSPENDED';
