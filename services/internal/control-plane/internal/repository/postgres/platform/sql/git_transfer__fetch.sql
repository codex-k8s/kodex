-- name: git_transfer__fetch :exec
UPDATE control_plane.workspace_git_transfers t SET invocation_ref=@invocation
FROM control_plane.integration_invocations i JOIN control_plane.integration_grants g ON g.id=i.grant_id
WHERE t.ref=@ref AND t.organization_id=@org::uuid AND t.project_id=@project::uuid AND t.direction='FETCH'
 AND t.grant_ref=g.ref AND t.target_digest=@target AND t.source_ref=i.ref AND t.retired_at IS NULL AND t.next_offset=t.total_bytes
 AND t.invocation_ref IS NULL AND i.organization_id=t.organization_id AND i.ref=@invocation AND i.state='RUNNING'
 AND i.operation IN('github.git.fetch','gitlab.git.fetch') AND i.lease_ref=@lease AND i.lease_expires_at>clock_timestamp() AND i.bounded_input->>'head_sha'=@head;
