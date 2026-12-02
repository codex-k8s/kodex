-- name: proof_owner_find_subject :one
SELECT id::text, active
FROM control_plane.subjects
WHERE organization_id = $1::uuid AND external_subject_digest = $2
