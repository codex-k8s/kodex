-- name: support__active :one
SELECT EXISTS (
    SELECT 1 FROM control_plane.support_views
    WHERE organization_id=$1::uuid AND actor_id=$2::uuid AND session_digest=$3 AND state='ACTIVE'
);
