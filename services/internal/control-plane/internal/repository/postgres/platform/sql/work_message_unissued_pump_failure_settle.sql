-- name: work_message_unissued_pump_failure_settle :exec
WITH target AS (
    SELECT message.id, delivery.ref
    FROM control_plane.work_messages message
    JOIN control_plane.work_message_deliveries delivery ON delivery.message_id=message.id
    WHERE message.organization_id=@organization_id::uuid AND message.mode IN ('STEER','QUEUE','INTERRUPT')
      AND delivery.session_id=@session_id::uuid AND delivery.ref=@delivery_ref
      AND delivery.state='ACCEPTED' AND delivery.claim_token='' AND delivery.claim_lease_id IS NULL
      AND delivery.claim_generation IS NULL AND NOT delivery.readback_only
    FOR UPDATE OF message SKIP LOCKED
), settled AS (
    UPDATE control_plane.work_message_deliveries delivery SET state='FAILED', reason='DELIVERY_UNAVAILABLE'
    FROM target
    WHERE delivery.ref=target.ref AND delivery.state='ACCEPTED' AND delivery.claim_token=''
      AND delivery.claim_lease_id IS NULL AND delivery.claim_generation IS NULL AND NOT delivery.readback_only
    RETURNING delivery.message_id
)
UPDATE control_plane.work_messages message SET version=version+1
FROM settled WHERE message.id=settled.message_id;
