-- name: git_transfer__garbage :many
SELECT t.ref,p.part_offset,p.object_key,COALESCE(p.object_version,''),p.part_digest,LEAST(524288,t.total_bytes-p.part_offset)
FROM control_plane.workspace_git_transfers t
JOIN control_plane.workspace_git_parts p ON p.transfer_ref=t.ref
WHERE t.organization_id=@org::uuid AND t.retired_at<clock_timestamp()-interval '30 seconds'
ORDER BY t.retired_at,p.part_offset LIMIT 8 FOR UPDATE OF p SKIP LOCKED;
