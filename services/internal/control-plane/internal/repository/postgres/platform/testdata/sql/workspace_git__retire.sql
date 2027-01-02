-- name: workspace_git__retire :many
WITH stale AS (
 UPDATE control_plane.workspace_git_transfers SET retired_at=clock_timestamp()-interval '1 minute'
 WHERE ref=$1 RETURNING ref)
SELECT object_key,object_version FROM control_plane.workspace_git_parts
WHERE transfer_ref IN (SELECT ref FROM stale);
