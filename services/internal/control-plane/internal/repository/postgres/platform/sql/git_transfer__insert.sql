-- name: git_transfer__insert :exec
INSERT INTO control_plane.workspace_git_parts(transfer_ref,part_offset,part_digest,object_key)
VALUES(@ref,@offset,@checksum,@key)
ON CONFLICT DO NOTHING;
