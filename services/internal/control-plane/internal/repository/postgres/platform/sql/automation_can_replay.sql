-- name: automation_can_replay :one
SELECT NOT EXISTS(SELECT 1 FROM control_plane.automation_actions
 WHERE event_id=$1::uuid AND state IN ('PENDING','QUEUED','RETRY_WAIT','CLAIMED','SENDING','STARTED','UNKNOWN'))
