-- name: git_transfer__reserve :exec
INSERT INTO control_plane.workspace_git_transfers(ref,organization_id,project_id,direction,source_ref,grant_ref,target_digest,bundle_digest,total_bytes)
SELECT @ref,@org::uuid,@project::uuid,@direction,@source,@grant,@target,@digest,@total
WHERE (SELECT count(*) FROM control_plane.workspace_git_transfers WHERE organization_id=@org::uuid AND source_ref=@source AND retired_at IS NULL)<4
ON CONFLICT DO NOTHING;
