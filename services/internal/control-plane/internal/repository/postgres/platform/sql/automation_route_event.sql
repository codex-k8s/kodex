-- name: automation_route_event :exec
UPDATE control_plane.automation_events SET state=$2,reason=$3,version=version+1,updated_at=clock_timestamp()
 WHERE id=$1::uuid AND state='PENDING'
