-- name: automation_cancel_event :exec
WITH cancelled AS (
 UPDATE control_plane.automation_actions SET state='CANCELLED',version=version+1,reason='CANCELLED',updated_at=clock_timestamp()
 WHERE event_id=$1::uuid AND state IN ('PENDING','QUEUED','RETRY_WAIT','CLAIMED')
 RETURNING id,generation
), retired AS (
 UPDATE control_plane.automation_attempts t SET outcome='CANCELLED',completed_at=clock_timestamp()
 FROM cancelled c WHERE t.action_id=c.id AND t.generation=c.generation AND t.outcome='CLAIMED'
)
UPDATE control_plane.automation_events SET state='CANCELLED',version=version+1,reason='CANCELLED',updated_at=clock_timestamp()
 WHERE id=$1::uuid AND version=$2 AND state<>'CANCELLED'
 AND (state='PENDING' OR EXISTS(SELECT 1 FROM cancelled))
