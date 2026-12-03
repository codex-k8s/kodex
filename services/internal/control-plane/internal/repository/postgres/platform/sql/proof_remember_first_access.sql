-- name: proof_remember_first_access :one
UPDATE control_plane.subjects
SET proof_first_access_pending = true
WHERE organization_id = $1::uuid AND id = $2::uuid AND active AND kind = 'USER'
  AND (proof_first_access_pending OR $3::boolean)
RETURNING proof_first_access_pending;
