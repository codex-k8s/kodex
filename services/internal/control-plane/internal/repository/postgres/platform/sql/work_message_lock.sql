-- name: work_message_lock :one
SELECT message.id::text, message.version, message.cancel_key, message.cancel_version, message.mode
FROM control_plane.work_messages message
JOIN control_plane.runs root ON root.id = message.root_run_id AND root.organization_id = message.organization_id
WHERE message.organization_id = @organization_id::uuid AND root.ref = @root_run_ref
  AND message.actor_id = @actor_id::uuid AND message.ref = @message_ref
FOR UPDATE OF message
