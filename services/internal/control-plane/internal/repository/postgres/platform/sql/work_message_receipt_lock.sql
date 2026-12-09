-- name: work_message_receipt_lock :one
SELECT message.id::text, message.mode, delivery.state
FROM control_plane.work_message_deliveries delivery
JOIN control_plane.work_messages message ON message.id = delivery.message_id
WHERE message.organization_id = @organization_id::uuid AND delivery.session_id = @session_id::uuid
  AND delivery.ref = @delivery_ref AND delivery.native_id = @native_id AND delivery.claim_token = @claim_token
  AND delivery.claim_lease_id = @lease_id::uuid AND delivery.claim_generation = @generation::bigint
FOR UPDATE OF message
