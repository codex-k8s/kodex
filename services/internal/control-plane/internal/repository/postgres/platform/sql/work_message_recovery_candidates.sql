-- name: work_message_recovery_candidates :many
SELECT pending.ref, pending.session_id::text
FROM (
    SELECT DISTINCT ON (delivery.session_id) delivery.ref, delivery.session_id, message.seq
    FROM control_plane.work_message_deliveries delivery
    JOIN control_plane.work_messages message ON message.id=delivery.message_id
    JOIN control_plane.runs root ON root.id=message.root_run_id AND root.organization_id=message.organization_id
    JOIN control_plane.projects project ON project.id=root.project_id AND project.organization_id=root.organization_id
    JOIN control_plane.sessions session ON session.id=delivery.session_id AND session.organization_id=message.organization_id
      AND session.project_id=project.id
    JOIN control_plane.session_storage storage ON storage.session_id=session.id AND storage.organization_id=session.organization_id
    WHERE message.organization_id=@organization_id::uuid AND message.mode IN ('STEER','QUEUE','INTERRUPT')
      AND delivery.state='ACCEPTED' AND delivery.claim_token='' AND delivery.recovery_run_ref=''
      AND project.lifecycle='ACTIVE' AND session.state='ACTIVE' AND session.target_type IN ('AGENT','WORKFLOW')
      AND storage.state='LIVE' AND storage.native_checkpoint->>'version'=@native_version
      AND storage.native_writer_lease_ref IS NULL
      AND NOT control_plane.session_workspace_snapshot_failed(session.organization_id, session.project_id, session.id)
      AND NOT EXISTS (SELECT 1 FROM control_plane.work_message_pauses pause WHERE pause.session_id=session.id)
      AND NOT EXISTS (SELECT 1 FROM control_plane.session_turns turn WHERE turn.session_id=session.id AND turn.state IN ('QUEUED','RUNNING'))
      AND NOT EXISTS (SELECT 1 FROM control_plane.runs run WHERE run.session_id=session.id
          AND run.organization_id=session.organization_id AND run.state IN ('RUNNING','QUEUED','WAITING_HUMAN','CANCELLING'))
    ORDER BY delivery.session_id, message.seq
) pending
ORDER BY pending.seq
LIMIT @limit;
