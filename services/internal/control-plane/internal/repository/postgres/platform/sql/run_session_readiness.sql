-- name: run_session_readiness :one
-- Вызывается только после canonical GetRun eligibility в той же read-only tx.
SELECT session.ref, COALESCE(storage.state, 'UNTRACKED'), COALESCE(storage.native_checkpoint->>'version', ''),
       EXISTS (
           SELECT 1 FROM control_plane.provider_accounts account
           JOIN control_plane.provider_credential_revisions credential
             ON credential.id = account.current_credential_revision_id
            AND credential.organization_id = run.organization_id
           WHERE account.id = COALESCE((SELECT provider_account_id FROM control_plane.session_model_binding(session.organization_id,session.id)), session.provider_account_id)
             AND account.organization_id = run.organization_id
             AND account.state = 'AUTHORIZED' AND account.enabled
       ),
       EXISTS (
           SELECT 1 FROM control_plane.run_nodes current_node
           JOIN control_plane.run_nodes earlier ON earlier.organization_id = run.organization_id
           JOIN control_plane.runs earlier_run ON earlier_run.id = earlier.run_id
             AND earlier_run.organization_id = run.organization_id
           WHERE current_node.run_id = run.id AND current_node.organization_id = run.organization_id
             AND current_node.type = 'AGENT_EXECUTION' AND current_node.state = 'QUEUED'
             AND earlier_run.session_id = session.id AND earlier_run.root_run_id <> run.root_run_id
             AND (earlier_run.dispatch_priority > run.dispatch_priority
                  OR (earlier_run.dispatch_priority = run.dispatch_priority AND earlier.created_at < current_node.created_at))
             AND earlier.type = 'AGENT_EXECUTION' AND earlier.state IN ('QUEUED','RUNNING','WAITING')
       ),
       control_plane.session_workspace_snapshot_failed(session.organization_id, session.project_id, session.id),
       COALESCE(task.ref, ''), COALESCE(task.kind, ''), COALESCE(task.state, ''),
       COALESCE(task.attempt, 0), COALESCE(task.maximum_attempts, 0), COALESCE(task.safe_error_code, ''),
       run.state IN ('RUNNING','QUEUED','CANCELLED') AND EXISTS (
           SELECT 1
           FROM control_plane.session_workspace_storage workspace
           JOIN control_plane.runtime_leases writer ON writer.id = workspace.writer_lease_id
             AND writer.organization_id = workspace.organization_id AND writer.run_id = run.id
           JOIN control_plane.run_nodes pending ON pending.id = writer.node_id
             AND pending.organization_id = run.organization_id AND pending.run_id = run.id
             AND pending.agent_id = workspace.agent_id AND pending.type = 'AGENT_EXECUTION'
             -- Отмена закрывает задание, но не подтверждает остановку прежнего исполнителя.
             AND (run.state = 'CANCELLED' OR pending.state = 'QUEUED')
           WHERE workspace.organization_id = run.organization_id AND workspace.session_id = session.id
             AND workspace.project_id = run.project_id AND workspace.state = 'BLOCKED'
             AND NOT workspace.writer_released
       ) OR (
           -- Без SESSION_WORKSPACE_V2 нет отдельного подтверждения освобождения Pod.
           -- До позднего снимка сохраняем запрет смены исполнителя даже при LIVE.
           run.state IN ('RUNNING','QUEUED','CANCELLED','FAILED')
           AND storage.native_writer_lease_ref IS NOT NULL
           AND NOT EXISTS (
               SELECT 1 FROM control_plane.session_workspace_storage workspace
               WHERE workspace.organization_id=session.organization_id AND workspace.session_id=session.id
           )
           AND NOT EXISTS (
               SELECT 1 FROM control_plane.runtime_leases writer
               JOIN control_plane.runs source ON source.id=writer.run_id AND source.organization_id=session.organization_id
               WHERE writer.organization_id=session.organization_id AND source.session_id=session.id
                 AND writer.ref=storage.native_writer_lease_ref AND writer.runtime_revision_id=storage.native_writer_revision_id
                 AND writer.state='CLAIMED' AND writer.expires_at>statement_timestamp()
           )
       )
FROM control_plane.runs run
JOIN control_plane.sessions session ON session.id = run.session_id AND session.organization_id = run.organization_id
LEFT JOIN control_plane.session_storage storage ON storage.session_id = session.id AND storage.organization_id = run.organization_id
LEFT JOIN LATERAL (
    SELECT candidate.ref, candidate.kind, candidate.state, candidate.attempt,
           candidate.maximum_attempts, candidate.safe_error_code
    FROM control_plane.session_archive_tasks candidate
    WHERE candidate.session_id = session.id AND candidate.organization_id = run.organization_id
      AND candidate.kind IN ('SNAPSHOT','RESTORE','DELETE_PVC')
    ORDER BY candidate.created_at DESC, candidate.ref DESC
    LIMIT 1
) task ON true
WHERE run.organization_id = @organization_id::uuid AND run.ref = @run_ref AND session.ref = @session_ref;
