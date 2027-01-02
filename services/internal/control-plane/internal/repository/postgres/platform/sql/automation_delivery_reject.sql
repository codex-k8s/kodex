-- name: automation_delivery_reject :exec
UPDATE control_plane.automation_actions SET state='REJECTED',reason='DESTINATION_UNAVAILABLE',
 version=version+1,updated_at=clock_timestamp() WHERE id=$1::uuid AND generation=$2 AND state IN ('QUEUED','RETRY_WAIT')
