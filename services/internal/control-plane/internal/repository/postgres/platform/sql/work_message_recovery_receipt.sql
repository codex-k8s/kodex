-- name: work_message_recovery_receipt :exec
UPDATE control_plane.work_message_deliveries
SET recovery_run_ref=@run_ref,
    state=CASE WHEN @reason::text='' THEN state ELSE 'FAILED' END,
    reason=@reason
WHERE ref=@delivery_ref AND message_id=@message_id::uuid
  AND state='ACCEPTED' AND claim_token='' AND recovery_run_ref='';
