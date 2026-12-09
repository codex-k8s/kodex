-- name: work_message_add_recipient :exec
INSERT INTO control_plane.work_message_deliveries (ref, message_id, session_id, position, native_id, state, reason, recovery_run_ref)
VALUES (@delivery_ref, @message_id::uuid, @session_id::uuid, @position, @native_id, @state, @reason, @recovery_run_ref)
