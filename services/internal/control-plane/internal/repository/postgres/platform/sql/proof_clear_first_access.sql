-- name: proof_clear_first_access :exec
UPDATE control_plane.subjects
SET proof_first_access_pending = false
WHERE organization_id = $1::uuid AND id = $2::uuid AND proof_first_access_pending;
