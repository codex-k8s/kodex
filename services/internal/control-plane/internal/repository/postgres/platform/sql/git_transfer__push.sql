-- name: git_transfer__push :exec
UPDATE control_plane.workspace_git_transfers t SET invocation_ref=@invocation
FROM control_plane.runtime_leases l
WHERE t.ref=@ref AND t.organization_id=@org::uuid AND t.project_id=@project::uuid AND t.direction='PUSH'
 AND t.grant_ref=@grant AND t.target_digest=@target AND t.retired_at IS NULL AND t.next_offset=t.total_bytes
 AND (t.invocation_ref IS NULL OR t.invocation_ref=@invocation)
 AND l.organization_id=t.organization_id AND l.ref=t.source_ref AND l.run_id=@run::uuid AND l.node_id=@node::uuid
 AND l.state='CLAIMED' AND l.expires_at>clock_timestamp();
