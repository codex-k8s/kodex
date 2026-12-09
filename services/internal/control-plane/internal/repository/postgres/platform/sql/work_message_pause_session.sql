-- name: work_message_pause_session :exec
INSERT INTO control_plane.work_message_pauses (session_id) VALUES (@session_id::uuid)
ON CONFLICT (session_id) DO NOTHING
