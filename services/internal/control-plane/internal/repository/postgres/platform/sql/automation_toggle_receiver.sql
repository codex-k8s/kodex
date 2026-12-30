-- name: automation_toggle_receiver :exec
UPDATE control_plane.automation_receivers SET enabled=$4,version=version+1,updated_at=clock_timestamp()
WHERE organization_id=$1::uuid AND project_id=$2::uuid AND ref=$3 AND version=$5 AND enabled<>$4
