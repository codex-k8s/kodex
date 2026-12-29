-- name: session_continuation__admission :many
-- Команда передаёт заблокированную сессию, чтение — уже доступный запуск.
SELECT session.ref, session.target_type, COALESCE(session.project_id::text,''), session.state='ACTIVE',
       COALESCE(run.work_message_pump, false),
       control_plane.session_workspace_snapshot_failed(session.organization_id, session.project_id, session.id),
       EXISTS (
           SELECT 1 FROM control_plane.session_turns turn
           WHERE turn.organization_id=session.organization_id AND turn.session_id=session.id
             AND turn.state IN ('QUEUED','RUNNING')
       ),
       COALESCE(storage.session_id IS NOT NULL AND (storage.state IN ('ERROR','PURGED')
           OR storage.provider_account_id IS DISTINCT FROM session.provider_account_id
           OR storage.native_checkpoint->>'version' <> @native_version), false),
       EXISTS (
           SELECT 1 FROM control_plane.session_workspace_storage workspace
           WHERE workspace.organization_id=session.organization_id AND workspace.session_id=session.id
             AND (workspace.state IN ('BLOCKED','PURGED') OR storage.native_writer_lease_ref IS NOT NULL)
       ) OR (
           -- Без управляемой рабочей области владение историей остаётся у прежнего
           -- исполнителя и после отмены. Активная аренда сохраняет обычные правила очереди.
           storage.native_writer_lease_ref IS NOT NULL AND NOT EXISTS (
               SELECT 1 FROM control_plane.runtime_leases writer
               JOIN control_plane.runs source ON source.id=writer.run_id AND source.organization_id=session.organization_id
               WHERE writer.organization_id=session.organization_id AND source.session_id=session.id
                 AND writer.ref=storage.native_writer_lease_ref AND writer.runtime_revision_id=storage.native_writer_revision_id
                 AND writer.state='CLAIMED' AND writer.expires_at>statement_timestamp()
           )
       )
FROM control_plane.sessions session
LEFT JOIN control_plane.runs run ON run.organization_id=session.organization_id
  AND run.session_id=session.id AND run.ref=@run_ref
LEFT JOIN control_plane.session_storage storage ON storage.organization_id=session.organization_id
  AND storage.session_id=session.id
WHERE session.organization_id=@organization_id::uuid
  AND (session.id=ANY(ARRAY(SELECT unnest(@session_ids::text[])::uuid)) OR session.id=(
      SELECT source.session_id FROM control_plane.runs source
      WHERE source.organization_id=@organization_id::uuid AND source.ref=@run_ref
  ));
