-- name: work_message_cancel_recipients :exec
UPDATE control_plane.work_message_deliveries
SET state = CASE WHEN claim_token = '' THEN 'CANCELLED' ELSE 'CANCEL_PENDING' END,
    reason = '', poll_after = clock_timestamp()
WHERE message_id = @message_id::uuid AND state IN ('ACCEPTED', 'WAIT_STEP', 'WAIT_TASK')
