-- name: private_chat_allowed :one
SELECT control_plane.private_chat_allowed($1::uuid, $2::uuid, $3::text, $4::uuid)
