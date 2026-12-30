-- name: git_transfer__part :one
SELECT part_digest,object_key,COALESCE(object_version,'') FROM control_plane.workspace_git_parts
WHERE transfer_ref=@ref AND part_offset=@offset FOR UPDATE;
