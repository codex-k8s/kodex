-- name: support__latest :one
SELECT v.ref, v.subject_id::text, s.ref, s.display_name, v.state, v.expires_at,
       v.expires_at <= clock_timestamp(), v.request_digest, v.reason, v.ended_at, v.credential_revision
FROM control_plane.support_views v
JOIN control_plane.subjects s ON s.id=v.subject_id AND s.organization_id=v.organization_id
WHERE v.organization_id=$1::uuid AND v.actor_id=$2::uuid AND v.session_digest=$3
ORDER BY (v.state='ACTIVE') DESC, v.started_at DESC
LIMIT 1 FOR UPDATE OF v;
