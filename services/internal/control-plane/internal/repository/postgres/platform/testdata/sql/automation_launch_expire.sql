-- name: automation_launch_expire :exec
UPDATE control_plane.automation_actions
SET created_at=clock_timestamp()-interval '25 hours',next_attempt_at=clock_timestamp()
WHERE ref=$1 AND state='PENDING' AND run_id IS NULL
