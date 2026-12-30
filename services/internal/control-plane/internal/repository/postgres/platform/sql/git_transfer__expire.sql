-- name: git_transfer__expire :exec
WITH stale AS (
 SELECT t.ref FROM control_plane.workspace_git_transfers t
 WHERE t.organization_id=@org::uuid AND t.retired_at IS NULL
 AND t.created_at < clock_timestamp()-interval '5 minutes'
 AND NOT EXISTS (
   SELECT 1 FROM control_plane.integration_invocations i
   JOIN control_plane.runs r ON r.id=i.run_id
   JOIN control_plane.runs root ON root.id=r.root_run_id
   WHERE i.organization_id=t.organization_id AND i.ref=COALESCE(t.invocation_ref,t.source_ref)
   AND root.state IN ('RUNNING','WAITING_HUMAN') AND
     (i.state IN ('READY','RUNNING','WAITING_APPROVAL','UNKNOWN_OUTCOME')
      OR (t.direction='FETCH' AND i.state='SUCCEEDED' AND EXISTS(
         SELECT 1 FROM control_plane.runtime_leases l WHERE l.node_id=i.node_id AND l.state='CLAIMED' AND l.expires_at>clock_timestamp()))))
 AND NOT EXISTS (
   SELECT 1 FROM control_plane.runtime_leases l WHERE t.direction='PUSH' AND t.invocation_ref IS NULL
    AND l.organization_id=t.organization_id AND l.ref=t.source_ref AND l.state='CLAIMED' AND l.expires_at>clock_timestamp())
 ORDER BY t.created_at LIMIT 4 FOR UPDATE OF t SKIP LOCKED)
UPDATE control_plane.workspace_git_transfers t SET retired_at=clock_timestamp() FROM stale WHERE t.ref=stale.ref;
