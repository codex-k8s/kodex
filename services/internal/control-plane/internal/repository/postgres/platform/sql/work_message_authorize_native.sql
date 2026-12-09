-- name: work_message_authorize_native :many
SELECT delivery.native_id, COALESCE(message.attachment_set_id::text, ''), message.actor_id::text, root.project_id::text
FROM control_plane.work_message_deliveries delivery
JOIN control_plane.work_messages message ON message.id=delivery.message_id
JOIN control_plane.sessions session ON session.id=delivery.session_id AND session.organization_id=message.organization_id
JOIN control_plane.runs root ON root.id=message.root_run_id AND root.organization_id=message.organization_id
  AND root.project_id=session.project_id
JOIN control_plane.runtime_leases lease ON lease.id=@lease_id::uuid AND lease.organization_id=message.organization_id
JOIN control_plane.runtime_revisions revision ON revision.id=lease.runtime_revision_id AND revision.session_id=session.id
  AND revision.organization_id=session.organization_id AND revision.generation=lease.generation
JOIN control_plane.runs execution ON execution.id=lease.run_id AND execution.organization_id=session.organization_id
LEFT JOIN control_plane.catalog_access_targets coordinator ON coordinator.id=revision.agent_id
  AND coordinator.kind='AGENT' AND coordinator.organization_id=message.organization_id
JOIN control_plane.session_storage storage ON storage.session_id=session.id AND storage.organization_id=session.organization_id
  AND storage.native_writer_lease_ref=lease.ref AND storage.native_writer_revision_id=revision.id
JOIN control_plane.catalog_access_targets target ON target.id=root.id AND target.organization_id=root.organization_id AND target.kind='RUN'
JOIN control_plane.catalog_access_targets recipient ON recipient.id=lease.run_id
  AND recipient.organization_id=root.organization_id AND recipient.kind='RUN'
JOIN control_plane.catalog_access_targets destination ON destination.organization_id=session.organization_id
  AND destination.kind=session.target_type AND destination.ref=session.target_ref
WHERE message.organization_id=@organization_id::uuid AND session.id=@session_id::uuid
  AND lease.state='CLAIMED' AND lease.expires_at>clock_timestamp()
  AND control_plane.runtime_execution_before_deadline(lease.organization_id,lease.run_id)
  AND delivery.native_id = ANY(@native_ids::text[]) AND delivery.claim_token <> ''
  AND message.mode IN ('STEER','QUEUE','INTERRUPT')
  AND NOT EXISTS (SELECT 1 FROM control_plane.work_message_pauses pause WHERE pause.session_id=session.id)
  AND (
      (@purpose::text='MODEL' AND delivery.state IN ('ACCEPTED','WAIT_STEP','WAIT_TASK','DELIVERED'))
      OR (@purpose='RESUME' AND revision.safe_snapshot->'workMessagePump'='true'::jsonb
          AND delivery.state IN ('ACCEPTED','WAIT_STEP','WAIT_TASK')
          AND NOT EXISTS (
              SELECT 1 FROM control_plane.work_message_deliveries pending
              JOIN control_plane.work_messages control ON control.id=pending.message_id AND control.organization_id=session.organization_id
              WHERE pending.session_id=session.id AND control.mode='STOP'
                AND pending.state IN ('ACCEPTED','CANCEL_PENDING')
          ))
  )
  AND control_plane.catalog_resource_visible(message.organization_id,message.actor_id,'run.view',
      target.kind,target.id,target.project_id,target.owner_id,target.related_ids,statement_timestamp())
  AND control_plane.catalog_resource_visible(message.organization_id,message.actor_id,'run.view',
      recipient.kind,recipient.id,recipient.project_id,recipient.owner_id,recipient.related_ids,statement_timestamp())
  AND control_plane.catalog_resource_visible(message.organization_id,message.actor_id,
      CASE session.target_type WHEN 'AGENT' THEN 'agent.launch' WHEN 'WORKFLOW' THEN 'workflow.launch' ELSE '' END,
      destination.kind,destination.id,destination.project_id,destination.owner_id,destination.related_ids,statement_timestamp())
  AND (execution.target_type<>'WORKFLOW' OR NOT execution.work_message_pump
      OR control_plane.catalog_resource_visible(message.organization_id,message.actor_id,'agent.launch',
          coordinator.kind,coordinator.id,coordinator.project_id,coordinator.owner_id,coordinator.related_ids,statement_timestamp()))
  AND (message.mode<>'INTERRUPT'
      OR control_plane.catalog_resource_visible(message.organization_id,message.actor_id,'run.cancel',
          recipient.kind,recipient.id,recipient.project_id,recipient.owner_id,recipient.related_ids,statement_timestamp())
      OR control_plane.catalog_resource_visible(message.organization_id,message.actor_id,'run.cancel.own',
          recipient.kind,recipient.id,recipient.project_id,recipient.owner_id,recipient.related_ids,statement_timestamp()))
ORDER BY delivery.native_id;
