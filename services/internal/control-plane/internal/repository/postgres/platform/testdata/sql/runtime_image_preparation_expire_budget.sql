-- name: runtime_image_preparation_expire_budget :exec
UPDATE control_plane.runtime_image_preparations
SET deadline_at = to_timestamp($2::bigint),
    claim_expires_at = to_timestamp($2::bigint),
    work = $3::jsonb
WHERE ref = $1 AND state = 'OPEN';
