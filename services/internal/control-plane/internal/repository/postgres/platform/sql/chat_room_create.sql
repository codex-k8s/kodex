-- name: chat_room_create :one
INSERT INTO control_plane.chat_rooms(ref,organization_id,project_id,creator_id,title,user_refs,agent_refs,create_key,create_digest)
VALUES($1,$2::uuid,$3::uuid,$4::uuid,$5,$6,$7,$8,$9)
ON CONFLICT(organization_id,creator_id,create_key) DO NOTHING
RETURNING ref
