-- name: work_message_rows :many
SELECT message.ref, root.ref, message.seq, message.version, subject.display_name, message.content,
       message.mode, message.created_at, message.actor_id = @actor_id::uuid AS mine,
       CASE WHEN attachment_set.id IS NOT NULL AND NOT EXISTS (
           SELECT 1 FROM control_plane.attachment_set_items item
           LEFT JOIN control_plane.catalog_access_targets target ON target.id=item.artifact_id
              AND target.organization_id=message.organization_id AND target.kind='ARTIFACT'
           WHERE item.attachment_set_id=attachment_set.id
             AND NOT COALESCE(control_plane.catalog_resource_visible(message.organization_id, @actor_id::uuid,
                 'artifact.view', target.kind, target.id, target.project_id, target.owner_id, target.related_ids,
                 transaction_timestamp(), false), FALSE)
       ) THEN attachment_set.ref ELSE '' END AS attachment_set_ref,
       COALESCE((
           SELECT jsonb_agg(jsonb_build_object('sessionRef', session.ref, 'state', delivery.state,
               'reason', delivery.reason) ORDER BY delivery.position)
           FROM control_plane.work_message_deliveries delivery
           JOIN control_plane.sessions session ON session.id = delivery.session_id
              AND session.organization_id = message.organization_id
           WHERE delivery.message_id = message.id
       ), '[]'::jsonb) AS recipients
FROM control_plane.work_messages message
JOIN control_plane.runs root ON root.id = message.root_run_id AND root.root_run_id = root.id
JOIN control_plane.subjects subject ON subject.id = message.actor_id AND subject.organization_id = message.organization_id
LEFT JOIN control_plane.attachment_sets attachment_set ON attachment_set.id = message.attachment_set_id
   AND attachment_set.organization_id = message.organization_id
WHERE message.organization_id = @organization_id::uuid AND root.ref = @root_run_ref
  AND (@message_ref::text = '' OR message.ref = @message_ref)
  AND message.seq > @after_sequence::bigint
  AND (message.actor_id = @actor_id::uuid OR EXISTS (
      SELECT 1 FROM control_plane.work_message_deliveries delivery
      JOIN control_plane.sessions session ON session.id = delivery.session_id
         AND session.organization_id = message.organization_id
      WHERE delivery.message_id = message.id AND session.ref = ANY(@visible_session_refs::text[])
  ))
ORDER BY message.seq
LIMIT @limit
