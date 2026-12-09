-- name: work_message_insert :one
INSERT INTO control_plane.work_messages (ref, organization_id, root_run_id, actor_id, attachment_set_id, mode, content, request_key, request_digest)
SELECT @message_ref, root.organization_id, root.id, @actor_id::uuid, NULLIF(@attachment_set_id, '')::uuid, @mode, @content, @request_key, @request_digest
FROM control_plane.runs root
WHERE root.organization_id = @organization_id::uuid AND root.ref = @root_run_ref AND root.root_run_id = root.id
RETURNING id::text
