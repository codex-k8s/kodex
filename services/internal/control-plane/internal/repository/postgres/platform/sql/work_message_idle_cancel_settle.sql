-- name: work_message_idle_cancel_settle :exec
WITH target AS (
    SELECT message.id, delivery.ref
    FROM control_plane.work_messages message
    JOIN control_plane.work_message_deliveries delivery ON delivery.message_id=message.id
    WHERE message.organization_id=@organization_id::uuid AND message.mode IN ('STEER','QUEUE','INTERRUPT')
      AND delivery.session_id=@session_id::uuid AND delivery.ref=@delivery_ref
      AND delivery.state='CANCEL_PENDING' AND delivery.claim_token<>'' AND delivery.poll_after<=transaction_timestamp()-@grace_seconds::integer*interval '1 second'
    FOR UPDATE OF message SKIP LOCKED
), settled AS (
    UPDATE control_plane.work_message_deliveries delivery SET state='FAILED', reason='CANCEL_OUTCOME_UNKNOWN'
    FROM target
    WHERE delivery.ref=target.ref AND delivery.state='CANCEL_PENDING' AND delivery.poll_after<=transaction_timestamp()-@grace_seconds::integer*interval '1 second'
    RETURNING delivery.message_id
)
UPDATE control_plane.work_messages message SET version=version+1
FROM settled WHERE message.id=settled.message_id;
