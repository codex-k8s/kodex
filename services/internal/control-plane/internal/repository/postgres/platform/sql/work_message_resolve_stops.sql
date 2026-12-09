-- name: work_message_resolve_stops :exec
WITH targets AS (
    SELECT message.id
    FROM control_plane.work_messages message
    JOIN control_plane.work_message_deliveries delivery ON delivery.message_id=message.id
    WHERE delivery.session_id=@session_id::uuid AND message.mode='STOP'
      AND delivery.state IN ('ACCEPTED','CANCEL_PENDING')
    ORDER BY message.seq
    FOR UPDATE OF message
), settled AS (
    UPDATE control_plane.work_message_deliveries delivery SET state='STOPPED', reason=''
    FROM targets WHERE delivery.message_id=targets.id AND delivery.session_id=@session_id::uuid
      AND delivery.state IN ('ACCEPTED','CANCEL_PENDING')
    RETURNING message_id
)
UPDATE control_plane.work_messages message SET version=version+1
FROM settled WHERE message.id=settled.message_id;
