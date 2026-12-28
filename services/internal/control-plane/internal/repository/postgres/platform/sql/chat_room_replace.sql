-- name: chat_room_replace :one
UPDATE control_plane.chat_rooms
SET version=version+1,user_refs=$4,agent_refs=$5,edit_key=$6,edit_digest=$7
WHERE organization_id=$1::uuid AND creator_id=$2::uuid AND ref=$3 AND version=$8
RETURNING version
