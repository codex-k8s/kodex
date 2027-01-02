-- name: automation_change_state :exec
UPDATE control_plane.automation_rules SET state=$3,
 signing_key=CASE WHEN $3<>'ARCHIVED' THEN signing_key END,
 endpoint_ref=CASE WHEN $3<>'ARCHIVED' THEN endpoint_ref END,
 version=version+1,updated_at=clock_timestamp()
WHERE id=$1::uuid AND version=$2
