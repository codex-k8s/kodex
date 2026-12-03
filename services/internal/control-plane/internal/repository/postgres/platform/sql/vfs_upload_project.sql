-- name: vfs_upload_project :one
SELECT id::text, name, version
FROM control_plane.projects
WHERE organization_id=@organization_id::uuid AND ref=@project_ref AND lifecycle='ACTIVE'
  AND (@authority_project_id='' OR id=NULLIF(@authority_project_id,'')::uuid);
