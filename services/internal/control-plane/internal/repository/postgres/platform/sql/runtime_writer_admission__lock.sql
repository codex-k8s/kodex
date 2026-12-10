-- name: runtime_writer_admission__lock :one
-- Проверяем часы после получения блокировок, в том числе при повторной выдаче метаданных.
WITH locked AS MATERIALIZED (
SELECT lease.writer_admission, revision.id::text AS revision_id, revision.run_id, session.id::text AS session_id,
       revision.agent_id::text AS agent_id, revision.project_id::text AS project_id, revision.safe_snapshot, lease.expires_at, lease.organization_id
FROM control_plane.runtime_leases lease
JOIN control_plane.runtime_revisions revision ON revision.id=lease.runtime_revision_id
    AND revision.organization_id=lease.organization_id AND revision.run_id=lease.run_id
    AND revision.node_id=lease.node_id AND revision.generation=lease.generation AND revision.input_digest=lease.input_digest
JOIN control_plane.run_nodes node ON node.id=revision.node_id AND node.organization_id=revision.organization_id
    AND node.run_id=revision.run_id AND node.root_run_id=revision.root_run_id AND node.attempt=revision.attempt
JOIN control_plane.sessions session ON session.id=revision.session_id AND session.organization_id=revision.organization_id
    AND session.project_id=revision.project_id
WHERE lease.organization_id=@organization_id::uuid AND lease.ref=@lease_ref
    AND lease.generation=@generation AND revision.revision_digest=@revision_digest
    AND lease.state='CLAIMED'
    AND lease.writer_admission IN ('PENDING','ADMITTED')
    AND node.state='RUNNING' AND session.state='ACTIVE'
    AND revision.safe_snapshot->>'runtimeProvider'='opencode'
    AND revision.safe_snapshot->>'assistantScope'='NONE'
FOR UPDATE OF session,lease
)
SELECT writer_admission, revision_id, run_id::text, session_id, agent_id, project_id, safe_snapshot
FROM locked
WHERE expires_at>clock_timestamp() AND control_plane.runtime_execution_before_deadline(organization_id,run_id);
