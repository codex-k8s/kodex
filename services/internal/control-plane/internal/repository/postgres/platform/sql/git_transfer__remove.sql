-- name: git_transfer__remove :exec
DELETE FROM control_plane.workspace_git_parts p USING control_plane.workspace_git_transfers t
 WHERE t.ref=p.transfer_ref AND t.organization_id=@org::uuid AND t.retired_at IS NOT NULL AND p.transfer_ref=@ref
 AND p.part_offset=@offset AND COALESCE(p.object_version,'')=@version AND p.object_key=@key;
