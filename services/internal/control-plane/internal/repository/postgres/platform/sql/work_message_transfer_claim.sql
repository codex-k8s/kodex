-- name: work_message_transfer_claim :one
SELECT delivery.readback_only OR delivery.state IN ('WAIT_STEP','WAIT_TASK')
FROM control_plane.work_message_deliveries delivery
JOIN control_plane.work_messages message ON message.id=delivery.message_id
WHERE message.organization_id=@organization_id::uuid
  AND message.attachment_set_id IS NOT NULL
  AND delivery.session_id=@session_id::uuid
  AND delivery.claim_lease_id=@lease_id::uuid AND delivery.claim_generation=@generation::bigint
  AND delivery.ref=@delivery_ref AND delivery.claim_token=@claim_token
  AND delivery.native_id=@native_id AND delivery.state IN ('ACCEPTED','WAIT_STEP','WAIT_TASK')
  AND NOT EXISTS (
      SELECT 1 FROM control_plane.work_message_deliveries pending
      JOIN control_plane.work_messages control ON control.id=pending.message_id
      WHERE pending.session_id=delivery.session_id AND control.organization_id=message.organization_id
        AND control.mode='STOP' AND pending.state IN ('ACCEPTED','CANCEL_PENDING')
  )
FOR SHARE OF delivery;
