-- name: chat_room_lock :one
SELECT version FROM control_plane.chat_rooms
WHERE organization_id=$1::uuid AND ref=$2 AND $3::text=ANY(user_refs)
FOR UPDATE
