-- name: work_message_cancel_commit :exec
UPDATE control_plane.work_messages SET cancel_key = @cancel_key, cancel_version = version, version = version + 1
WHERE id = @message_id::uuid
