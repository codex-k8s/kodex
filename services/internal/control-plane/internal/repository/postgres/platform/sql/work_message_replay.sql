-- name: work_message_replay :one
SELECT message.ref, message.request_digest
FROM control_plane.work_messages message
JOIN control_plane.runs root ON root.id = message.root_run_id AND root.organization_id = message.organization_id
WHERE message.organization_id = @organization_id::uuid AND root.ref = @root_run_ref
  AND message.actor_id = @actor_id::uuid AND message.request_key = @request_key
