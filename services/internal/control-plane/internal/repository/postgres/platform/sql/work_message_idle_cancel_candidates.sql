-- name: work_message_idle_cancel_candidates :many
SELECT delivery.ref, session.id::text
FROM control_plane.work_message_deliveries delivery
JOIN control_plane.work_messages message ON message.id=delivery.message_id
JOIN control_plane.sessions session ON session.id=delivery.session_id AND session.organization_id=message.organization_id
WHERE message.organization_id=@organization_id::uuid AND message.mode IN ('STEER','QUEUE','INTERRUPT')
  AND delivery.state='CANCEL_PENDING' AND delivery.claim_token<>'' AND delivery.poll_after<=transaction_timestamp()-@grace_seconds::integer*interval '1 second'
  AND (@delivery_ref::text='' OR delivery.ref=@delivery_ref::text)
  AND NOT EXISTS (
      SELECT 1 FROM control_plane.session_turns turn
      WHERE turn.organization_id=session.organization_id AND turn.session_id=session.id
        AND turn.state IN ('QUEUED','RUNNING')
  )
  AND NOT EXISTS (
      SELECT 1 FROM control_plane.runtime_leases lease
      JOIN control_plane.run_nodes node ON node.id=lease.node_id AND node.organization_id=lease.organization_id
      JOIN control_plane.session_turns turn ON turn.id=node.turn_id AND turn.organization_id=node.organization_id
      WHERE lease.organization_id=session.organization_id AND turn.session_id=session.id AND lease.state='CLAIMED'
  )
  AND NOT EXISTS (
      SELECT 1 FROM control_plane.runs run
      WHERE run.organization_id=session.organization_id AND run.session_id=session.id
        AND run.state IN ('QUEUED','RUNNING','WAITING_HUMAN','CANCELLING')
  )
  AND NOT EXISTS (
      SELECT 1 FROM control_plane.work_message_pauses pause
      JOIN control_plane.session_storage storage ON storage.session_id=pause.session_id
         AND storage.organization_id=session.organization_id
      WHERE pause.session_id=session.id AND session.state='ACTIVE'
        AND storage.state='LIVE' AND storage.native_checkpoint->>'version'=@native_version
        AND storage.native_writer_lease_ref IS NULL
  )
ORDER BY delivery.poll_after, delivery.ref
LIMIT @limit;
