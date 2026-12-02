-- name: vfs_upload_agent :one
SELECT ref, name, version,
       state<>'ARCHIVED' AND 'platform.artifact.manage'=ANY(capabilities)
FROM control_plane.agents
WHERE organization_id=@organization_id::uuid AND project_id=@project_id::uuid
  AND ref=@target_ref AND system_key IS NULL AND (state<>'ARCHIVED' OR @allow_removal)
