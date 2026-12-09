-- name: work_message_recovery_origin :one
SELECT message.id::text, root.ref, message.mode, subject.ref, message.actor_id::text, session.ref,
       COALESCE(message.attachment_set_id::text, ''), project.id::text
FROM control_plane.work_message_deliveries delivery
JOIN control_plane.work_messages message ON message.id=delivery.message_id
JOIN control_plane.runs root ON root.id=message.root_run_id AND root.organization_id=message.organization_id
JOIN control_plane.projects project ON project.id=root.project_id AND project.organization_id=root.organization_id AND project.lifecycle='ACTIVE'
JOIN control_plane.sessions session ON session.id=delivery.session_id AND session.organization_id=message.organization_id AND session.project_id=project.id
JOIN control_plane.subjects subject ON subject.id=message.actor_id AND subject.organization_id=message.organization_id
WHERE message.organization_id=@organization_id::uuid AND delivery.session_id=@session_id::uuid AND delivery.ref=@delivery_ref
  AND message.mode IN ('STEER','QUEUE','INTERRUPT') AND delivery.state='ACCEPTED' AND delivery.claim_token=''
  AND delivery.recovery_run_ref=''
FOR UPDATE OF message SKIP LOCKED;
