-- name: role_images_progress_build :one
UPDATE control_plane.image_builds
SET stage = $4,
    progress_percent = $5,
    generated_dockerfile = COALESCE(NULLIF($6, ''), generated_dockerfile),
    version = version + 1,
    updated_at = clock_timestamp()
WHERE organization_id = $1::uuid
  AND id = $2::uuid
  AND version = $3
  AND ($6 = '' OR generated_dockerfile IN ('', $6))
RETURNING version, stage, progress_percent, updated_at
