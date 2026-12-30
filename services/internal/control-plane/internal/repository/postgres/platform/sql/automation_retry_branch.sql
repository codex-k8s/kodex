-- name: automation_retry_branch :exec
UPDATE control_plane.automation_actions a SET state=CASE WHEN target_type='WEBHOOK' THEN 'QUEUED' ELSE 'PENDING' END,
 reason='MANUAL_RETRY',version=version+1,next_attempt_at=clock_timestamp(),updated_at=clock_timestamp()
 WHERE event_id=$1::uuid AND ref=$2 AND version=$3 AND run_id IS NULL AND input IS NOT NULL AND attempt<100
 AND (state IN ('FAILED','DEAD_LETTER','REJECTED') OR state='UNKNOWN' AND EXISTS(
 SELECT 1 FROM control_plane.automation_receivers c WHERE c.id=a.receiver_id AND c.enabled AND c.idempotent AND c.version=a.target_version))
