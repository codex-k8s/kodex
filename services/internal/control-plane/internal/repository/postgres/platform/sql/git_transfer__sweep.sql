-- name: git_transfer__sweep :exec
DELETE FROM control_plane.workspace_git_transfers t WHERE ref IN(
 SELECT s.ref FROM control_plane.workspace_git_transfers s WHERE s.organization_id=@org::uuid AND s.retired_at IS NOT NULL
 AND NOT EXISTS (SELECT 1 FROM control_plane.workspace_git_parts p WHERE p.transfer_ref=s.ref) LIMIT 8 FOR UPDATE SKIP LOCKED);
