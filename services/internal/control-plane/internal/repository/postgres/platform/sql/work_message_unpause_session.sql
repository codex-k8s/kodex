-- name: work_message_unpause_session :exec
DELETE FROM control_plane.work_message_pauses WHERE session_id = @session_id::uuid
