-- name: work_message_lock_fixture :one
SELECT ref FROM control_plane.work_messages WHERE ref=$1 FOR UPDATE;
