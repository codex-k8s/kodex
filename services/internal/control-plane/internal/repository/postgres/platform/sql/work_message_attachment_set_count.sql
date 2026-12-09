-- name: work_message_attachment_set_count :one
SELECT item_count FROM control_plane.attachment_sets
WHERE id=@attachment_set_id::uuid AND organization_id=@organization_id::uuid
  AND project_id=@project_id::uuid AND created_by=@actor_id::uuid AND state='FINALIZED' AND purpose='SESSION_TURN'
