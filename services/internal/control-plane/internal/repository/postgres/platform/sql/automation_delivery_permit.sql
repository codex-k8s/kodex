-- name: automation_delivery_permit :one
WITH admitted AS (
 UPDATE control_plane.automation_attempts SET started_at=clock_timestamp(),outcome='SENDING'
 WHERE action_id=$1::uuid AND generation=$2 AND outcome='CLAIMED' AND expires_at>clock_timestamp()+interval '4 seconds'
 RETURNING action_id,expires_at
)
UPDATE control_plane.automation_actions a SET state='SENDING',version=version+1,updated_at=clock_timestamp()
 FROM admitted t WHERE a.id=t.action_id AND a.generation=$2 AND a.state='CLAIMED'
 RETURNING least(t.expires_at,clock_timestamp()+interval '28 seconds')
