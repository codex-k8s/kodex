-- name: chat_pins_read :one
SELECT version, items, last_idempotency_key, last_request_sha256
FROM control_plane.chat_pins
WHERE organization_id = @organization_id::uuid AND subject_id = @subject_id::uuid
