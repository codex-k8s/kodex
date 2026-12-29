-- name: chat_room_project :one
SELECT p.id::text FROM control_plane.projects p
WHERE p.organization_id=$1::uuid AND p.ref=$2
  AND control_plane.chat_project_access(p.organization_id,$3::uuid,p.id)
