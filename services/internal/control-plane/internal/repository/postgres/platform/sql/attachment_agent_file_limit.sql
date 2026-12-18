-- name: attachment_agent_file_limit :one
SELECT COALESCE(MIN(NULLIF(file_size_limit_mib, 0)), 0)
FROM control_plane.agents
WHERE organization_id = @organization_id::uuid AND project_id = @project_id::uuid
  AND ref = ANY(@refs::text[])
