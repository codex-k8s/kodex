-- name: automation_launch_defer :exec
UPDATE control_plane.automation_actions SET reason=$4,version=version+1,updated_at=clock_timestamp(),
 next_attempt_at=clock_timestamp()+interval '5 seconds'
WHERE organization_id=$1::uuid AND project_id=$2::uuid AND id=$3::uuid AND state='PENDING' AND run_id IS NULL
