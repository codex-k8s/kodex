-- name: work_message_session_control :one
SELECT EXISTS (SELECT 1 FROM control_plane.work_message_pauses pause WHERE pause.session_id=session.id),
       EXISTS (SELECT 1 FROM control_plane.session_turns turn
               WHERE turn.session_id=session.id AND turn.state IN ('QUEUED', 'RUNNING')),
       COALESCE(storage.native_writer_lease_ref IS NOT NULL, FALSE) OR EXISTS (
           SELECT 1 FROM control_plane.runtime_leases lease
           JOIN control_plane.run_nodes node ON node.id=lease.node_id AND node.organization_id=session.organization_id
           JOIN control_plane.session_turns turn ON turn.id=node.turn_id AND turn.organization_id=session.organization_id
           WHERE lease.organization_id=session.organization_id AND turn.session_id=session.id
             AND lease.state='CLAIMED'
       ),
       storage.native_writer_lease_ref IS NOT NULL AND NOT EXISTS (
           SELECT 1 FROM control_plane.runtime_leases writer
           JOIN control_plane.runs writer_run ON writer_run.id=writer.run_id AND writer_run.organization_id=writer.organization_id
           WHERE writer.organization_id=session.organization_id AND writer.ref=storage.native_writer_lease_ref
             AND writer_run.session_id=session.id AND writer.state='CLAIMED' AND writer.expires_at>statement_timestamp()
       ),
       COALESCE(storage.state='LIVE' AND storage.native_checkpoint->>'version'=@native_version, FALSE),
       EXISTS (
           SELECT 1 FROM control_plane.work_message_deliveries delivery
           JOIN control_plane.work_messages message ON message.id=delivery.message_id AND message.organization_id=session.organization_id
           WHERE delivery.session_id=session.id AND message.mode IN ('STEER','QUEUE','INTERRUPT')
             AND delivery.state IN ('ACCEPTED','WAIT_STEP','WAIT_TASK','CANCEL_PENDING')
       ),
       session.target_type='WORKFLOW' AND EXISTS (
           SELECT 1 FROM control_plane.runs run
           JOIN control_plane.run_nodes node ON node.run_id=run.id AND node.organization_id=run.organization_id
           JOIN control_plane.session_turns turn ON turn.id=node.turn_id AND turn.organization_id=run.organization_id
           WHERE run.session_id=session.id AND run.organization_id=session.organization_id AND turn.session_id=session.id
             AND node.type='AGENT_EXECUTION' AND node.materialization_state='MATERIALIZED'
       ),
       control_plane.session_workspace_snapshot_failed(session.organization_id, session.project_id, session.id)
FROM control_plane.sessions session
LEFT JOIN control_plane.session_storage storage ON storage.session_id=session.id AND storage.organization_id=session.organization_id
WHERE session.organization_id=@organization_id::uuid AND session.id=@session_id::uuid AND session.state='ACTIVE';
