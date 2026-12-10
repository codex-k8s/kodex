-- name: prompt_continuation_previous :one
SELECT revision.ref, revision.safe_snapshot
FROM control_plane.runtime_revisions revision
JOIN control_plane.sessions session ON session.id = revision.session_id
WHERE revision.organization_id = @organization_id::uuid AND session.ref = @session_ref
  AND NOT EXISTS (
      SELECT FROM control_plane.runtime_leases lease
      WHERE lease.organization_id=revision.organization_id AND lease.runtime_revision_id=revision.id
          AND lease.node_id=revision.node_id AND lease.generation=revision.generation
          AND lease.writer_admission='PENDING'
  )
ORDER BY revision.created_at DESC, revision.ref DESC
LIMIT 1;
