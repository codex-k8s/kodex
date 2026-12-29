-- name: support__close :one
UPDATE control_plane.support_views SET state=$5, ended_at=clock_timestamp()
WHERE organization_id=$1::uuid AND actor_id=$2::uuid AND session_digest=$3
  AND ref=$4 AND credential_revision=$6 AND state='ACTIVE'
RETURNING ref;
