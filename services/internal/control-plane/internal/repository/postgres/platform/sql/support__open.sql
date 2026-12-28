-- name: support__open :one
INSERT INTO control_plane.support_views(ref,organization_id,actor_id,subject_id,session_digest,request_digest,reason,credential_revision)
VALUES ($1,$2::uuid,$3::uuid,$4::uuid,$5,$6,$7,$8)
ON CONFLICT DO NOTHING
RETURNING expires_at;
