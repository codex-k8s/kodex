-- name: work_message_advance_version :exec
UPDATE control_plane.work_messages SET version = version + 1 WHERE id = @message_id::uuid
