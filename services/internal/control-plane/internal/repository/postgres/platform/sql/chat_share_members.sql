-- name: chat_share_members :many
SELECT ref,display_name FROM control_plane.subjects
WHERE organization_id=@organization_id::uuid AND id<>@actor_id::uuid AND active AND kind='USER'
  AND control_plane.chat_project_access(organization_id,id,@project_id::uuid)
ORDER BY display_name,ref
