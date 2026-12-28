-- name: chat_room_created :one
SELECT ref,create_digest FROM control_plane.chat_rooms
WHERE organization_id=$1::uuid AND creator_id=$2::uuid AND create_key=$3
