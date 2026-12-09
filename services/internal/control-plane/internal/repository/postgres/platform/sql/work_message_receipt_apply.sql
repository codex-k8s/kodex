-- name: work_message_receipt_apply :exec
UPDATE control_plane.work_message_deliveries
SET state = @state, reason = @reason, poll_after = clock_timestamp()
WHERE message_id = @message_id::uuid AND ref = @delivery_ref AND state = @previous_state
