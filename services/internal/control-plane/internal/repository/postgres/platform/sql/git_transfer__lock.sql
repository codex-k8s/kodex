-- name: git_transfer__lock :one
SELECT bundle_digest,total_bytes,next_offset,source_ref,target_digest,COALESCE(invocation_ref,'')
FROM control_plane.workspace_git_transfers
WHERE ref=@ref AND organization_id=@org::uuid AND project_id=@project::uuid AND direction=@direction AND grant_ref=@grant AND retired_at IS NULL
FOR UPDATE;
