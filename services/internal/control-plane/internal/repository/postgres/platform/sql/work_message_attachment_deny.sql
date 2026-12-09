-- name: work_message_attachment_deny :exec
UPDATE control_plane.work_message_deliveries
SET state=CASE WHEN @had_claim::boolean THEN 'CANCEL_PENDING' ELSE 'FAILED' END,
    reason=@reason, poll_after=clock_timestamp()+interval '5 seconds'
WHERE ref=@delivery_ref AND message_id=@message_id::uuid
  AND (reason<>@reason OR state<>CASE WHEN @had_claim::boolean THEN 'CANCEL_PENDING' ELSE 'FAILED' END)
