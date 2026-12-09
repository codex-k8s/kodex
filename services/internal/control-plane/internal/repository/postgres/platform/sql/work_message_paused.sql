-- name: work_message_paused :one
SELECT EXISTS (SELECT 1 FROM control_plane.work_message_pauses WHERE session_id=$1::uuid);
