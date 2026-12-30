-- name: automation_rotate_key :exec
UPDATE control_plane.automation_rules SET signing_key=$3::jsonb,endpoint_ref=coalesce(endpoint_ref,$4),
 version=version+1,updated_at=clock_timestamp()
 WHERE id=$1::uuid AND version=$2 AND state<>'ARCHIVED'
