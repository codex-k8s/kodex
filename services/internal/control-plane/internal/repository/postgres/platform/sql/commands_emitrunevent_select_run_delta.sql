-- name: commands_emitrunevent_select_run_delta :one
SELECT root.ref,
       root.state,
       root.result_summary,
       root.safe_error_code,
       root.safe_error_message,
       root.graph_revision,
       root.event_sequence,
       root.version,
       root.usage,
       COALESCE((
           SELECT array_agg(artifact.ref ORDER BY artifact.created_at)
           FROM control_plane.artifacts artifact
           JOIN control_plane.runs artifact_run ON artifact_run.id = artifact.run_id
           WHERE artifact_run.root_run_id = root.id
       ), '{}'::text[]),
       COALESCE((
           SELECT array_agg(gate.ref ORDER BY gate.created_at)
           FROM control_plane.owner_gates gate
           WHERE gate.root_run_id = root.id
       ), '{}'::text[]),
       root.started_at,
       root.finished_at,
       CASE WHEN root.state = 'QUEUED' THEN COALESCE(root.presentation_metadata->>'runtimeQueueReason', '') ELSE '' END,
       CASE WHEN root.state IN ('QUEUED','RUNNING') THEN (
           SELECT CASE WHEN workspace.state='WRITING' THEN 'QUIESCING' ELSE workspace.state END
           FROM control_plane.session_workspace_storage workspace
           WHERE workspace.organization_id=root.organization_id AND workspace.session_id=root.session_id
             AND workspace.project_id=root.project_id
             AND (workspace.state IN ('QUIESCING','CHECKPOINT_PENDING','RESTORE_READY','RESTORING')
                  OR (workspace.state='WRITING' AND NOT workspace.writer_released AND EXISTS (
                      SELECT 1 FROM control_plane.runtime_leases writer
                      WHERE writer.organization_id=workspace.organization_id AND writer.id=workspace.writer_lease_id
                        AND writer.state IN ('COMPLETED','CANCELLED','EXPIRED'))))
             AND (workspace.state <> 'CHECKPOINT_PENDING' OR NOT control_plane.session_workspace_snapshot_failed(
                      workspace.organization_id, workspace.project_id, workspace.session_id))
             AND EXISTS (SELECT 1 FROM control_plane.run_nodes pending
                         WHERE pending.organization_id=root.organization_id AND pending.run_id=root.id
                           AND pending.agent_id=workspace.agent_id AND pending.type='AGENT_EXECUTION'
                           AND pending.state='QUEUED')
       ) END
FROM control_plane.runs root
WHERE root.organization_id = $1::uuid
  AND root.id = $2::uuid
