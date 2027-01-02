-- name: git_transfer__advance :exec
WITH saved AS(
 UPDATE control_plane.workspace_git_parts SET object_version=@version
 WHERE transfer_ref=@ref AND part_offset=@offset AND part_digest=@checksum AND object_version IS NULL
 RETURNING transfer_ref)
UPDATE control_plane.workspace_git_transfers SET next_offset=@next
WHERE ref=(SELECT transfer_ref FROM saved) AND next_offset=@offset AND retired_at IS NULL;
