-- name: chat_room_sent :one
SELECT ref,request_digest FROM control_plane.chat_room_messages
WHERE organization_id=$1::uuid AND author_id=$2::uuid AND request_key=$3
