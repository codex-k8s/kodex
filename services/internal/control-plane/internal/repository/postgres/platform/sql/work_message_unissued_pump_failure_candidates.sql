-- name: work_message_unissued_pump_failure_candidates :many
SELECT delivery.ref, session.id::text
FROM control_plane.work_message_deliveries delivery
JOIN control_plane.work_messages message ON message.id=delivery.message_id
JOIN control_plane.runs root ON root.id=message.root_run_id AND root.organization_id=message.organization_id
JOIN control_plane.sessions session ON session.id=delivery.session_id AND session.organization_id=message.organization_id
  AND session.project_id=root.project_id
JOIN control_plane.runs pump ON pump.ref=delivery.recovery_run_ref AND pump.id=pump.root_run_id
  AND pump.session_id=session.id AND pump.organization_id=message.organization_id AND pump.project_id=root.project_id
  AND pump.initiated_by=message.actor_id AND pump.work_message_pump AND pump.state='FAILED'
JOIN control_plane.session_storage storage ON storage.organization_id=session.organization_id AND storage.session_id=session.id
WHERE message.organization_id=@organization_id::uuid AND message.mode IN ('STEER','QUEUE','INTERRUPT')
  AND (@delivery_ref::text='' OR delivery.ref=@delivery_ref::text)
  AND delivery.state='ACCEPTED' AND delivery.claim_token='' AND delivery.claim_lease_id IS NULL
  AND delivery.claim_generation IS NULL AND NOT delivery.readback_only
  AND storage.native_writer_lease_ref IS NULL
  AND pump.safe_error_code LIKE 'RUNTIME\_IMAGE\_PREPARATION\_%'
  AND NOT EXISTS (SELECT 1 FROM control_plane.work_message_pauses pause WHERE pause.session_id=session.id)
  AND EXISTS (
      SELECT 1 FROM control_plane.run_nodes node
      JOIN LATERAL (
          SELECT preparation.state FROM control_plane.runtime_image_preparations preparation
          WHERE preparation.organization_id=node.organization_id AND preparation.node_id=node.id
            AND preparation.execution_attempt=node.attempt AND preparation.execution_generation=1 AND preparation.state <> 'SUSPENDED'
          ORDER BY preparation.attempt DESC LIMIT 1
      ) last_preparation ON last_preparation.state='FAILED'
      WHERE node.organization_id=pump.organization_id AND node.root_run_id=pump.id AND node.run_id=pump.id
        AND node.type='AGENT_EXECUTION' AND node.state='FAILED' AND node.safe_error_code=pump.safe_error_code
  )
  AND NOT EXISTS (
      SELECT 1 FROM control_plane.runtime_revisions revision WHERE revision.organization_id=pump.organization_id AND revision.run_id=pump.id
  )
  AND NOT EXISTS (
      SELECT 1 FROM control_plane.runtime_leases lease WHERE lease.organization_id=pump.organization_id AND lease.run_id=pump.id
  )
  AND NOT EXISTS (
      SELECT 1 FROM control_plane.session_turns turn WHERE turn.session_id=session.id
        AND turn.organization_id=session.organization_id AND turn.state IN ('QUEUED','RUNNING')
  )
  AND NOT EXISTS (
      SELECT 1 FROM control_plane.runs run WHERE run.session_id=session.id AND run.organization_id=session.organization_id
        AND run.state IN ('QUEUED','RUNNING','WAITING_HUMAN','CANCELLING')
  )
ORDER BY message.seq, delivery.position
LIMIT @limit;
