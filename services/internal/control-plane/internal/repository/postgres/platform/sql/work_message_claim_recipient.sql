-- name: work_message_claim_recipient :one
WITH candidate AS (
    SELECT delivery.ref, message.id AS message_id, message.mode, message.content, session.ref AS session_ref,
           message.attachment_set_id, message.actor_id, root.project_id,
           delivery.claim_token <> '' AS had_claim,
           delivery.state AS previous_state, delivery.reason AS previous_reason,
           storage.session_id IS NOT NULL AND message.mode <> 'STOP' AS has_cancel_writer,
           (delivery.claim_token <> '' AND (delivery.claim_lease_id IS DISTINCT FROM @lease_id::uuid
             OR delivery.claim_generation IS DISTINCT FROM @generation::bigint)) AS reclaim,
           COALESCE(
               control_plane.catalog_resource_visible(message.organization_id, message.actor_id, 'run.view',
                   target.kind, target.id, target.project_id, target.owner_id, target.related_ids, transaction_timestamp())
               AND control_plane.catalog_resource_visible(message.organization_id, message.actor_id, 'run.view',
                   recipient.kind, recipient.id, recipient.project_id, recipient.owner_id, recipient.related_ids, transaction_timestamp())
               AND (message.mode = 'STOP' OR control_plane.catalog_resource_visible(message.organization_id, message.actor_id,
                   CASE session.target_type WHEN 'AGENT' THEN 'agent.launch' WHEN 'WORKFLOW' THEN 'workflow.launch' ELSE '' END,
                   destination.kind, destination.id, destination.project_id, destination.owner_id, destination.related_ids,
                   transaction_timestamp()))
               AND (message.mode = 'STOP' OR execution.target_type <> 'WORKFLOW' OR NOT execution.work_message_pump
                   OR control_plane.catalog_resource_visible(message.organization_id, message.actor_id, 'agent.launch',
                       coordinator.kind, coordinator.id, coordinator.project_id, coordinator.owner_id, coordinator.related_ids,
                       transaction_timestamp()))
               AND (message.mode NOT IN ('STOP', 'INTERRUPT') OR
                   control_plane.catalog_resource_visible(message.organization_id, message.actor_id, 'run.cancel',
                       recipient.kind, recipient.id, recipient.project_id, recipient.owner_id, recipient.related_ids, transaction_timestamp()) OR
                   control_plane.catalog_resource_visible(message.organization_id, message.actor_id, 'run.cancel.own',
                       recipient.kind, recipient.id, recipient.project_id, recipient.owner_id, recipient.related_ids, transaction_timestamp())),
               FALSE
           ) AS eligible
    FROM control_plane.work_message_deliveries delivery
    JOIN control_plane.work_messages message ON message.id = delivery.message_id
    JOIN control_plane.sessions session ON session.id = delivery.session_id
       AND session.organization_id = message.organization_id
    JOIN control_plane.runs root ON root.id = message.root_run_id AND root.organization_id = message.organization_id
    JOIN control_plane.runs execution ON execution.id = @run_id::uuid AND execution.organization_id = message.organization_id
    JOIN control_plane.runtime_leases lease ON lease.id = @lease_id::uuid AND lease.organization_id = message.organization_id
       AND lease.run_id = execution.id AND lease.generation = @generation::bigint
    JOIN control_plane.runtime_revisions revision ON revision.id = lease.runtime_revision_id
       AND revision.organization_id = session.organization_id AND revision.session_id = session.id
       AND revision.generation = lease.generation
    LEFT JOIN control_plane.session_storage storage ON storage.organization_id = message.organization_id
       AND storage.session_id = session.id AND storage.native_writer_lease_ref = lease.ref
       AND storage.native_writer_revision_id = revision.id
    LEFT JOIN control_plane.catalog_access_targets coordinator ON coordinator.id = revision.agent_id
       AND coordinator.kind = 'AGENT' AND coordinator.organization_id = message.organization_id
    JOIN control_plane.catalog_access_targets target ON target.id = root.id AND target.organization_id = root.organization_id
       AND target.kind = 'RUN'
    LEFT JOIN control_plane.catalog_access_targets recipient ON recipient.id = @run_id::uuid
       AND recipient.organization_id = message.organization_id AND recipient.kind = 'RUN'
    LEFT JOIN control_plane.catalog_access_targets destination ON destination.organization_id = message.organization_id
       AND destination.kind = session.target_type AND destination.ref = session.target_ref
    WHERE message.organization_id = @organization_id::uuid AND session.id = @session_id::uuid
      AND delivery.state IN ('ACCEPTED', 'WAIT_STEP', 'WAIT_TASK', 'CANCEL_PENDING')
      AND delivery.poll_after <= clock_timestamp()
      AND (message.mode = 'STOP' OR delivery.state = 'CANCEL_PENDING' OR
           NOT EXISTS (SELECT 1 FROM control_plane.work_message_pauses pause WHERE pause.session_id = session.id))
    ORDER BY CASE
        WHEN message.mode = 'STOP' THEN 0
        WHEN delivery.state = 'CANCEL_PENDING' THEN 1
        WHEN message.mode = 'INTERRUPT' THEN 2
        WHEN message.mode = 'STEER' THEN 3 ELSE 4 END,
      (delivery.state IN ('WAIT_STEP', 'WAIT_TASK')), message.seq
    LIMIT 1
    FOR UPDATE OF message SKIP LOCKED
), next AS (
    SELECT candidate.*,
           eligible AND previous_state <> 'CANCEL_PENDING' AS may_send,
           (previous_state = 'CANCEL_PENDING' OR NOT eligible) AND had_claim AND mode <> 'STOP' AS must_cancel
    FROM candidate
), authority AS (
    SELECT next.*, may_send OR (must_cancel AND has_cancel_writer) AS may_claim
    FROM next
)
UPDATE control_plane.work_message_deliveries delivery
SET claim_lease_id = CASE WHEN authority.may_claim THEN @lease_id::uuid ELSE delivery.claim_lease_id END,
    claim_generation = CASE WHEN authority.may_claim THEN @generation::bigint ELSE delivery.claim_generation END,
    claim_token = CASE WHEN NOT authority.may_claim OR (delivery.claim_lease_id = @lease_id::uuid
                          AND delivery.claim_generation = @generation::bigint)
                       THEN delivery.claim_token ELSE @claim_token END,
    readback_only = delivery.readback_only OR (authority.may_claim AND authority.reclaim),
    state = CASE WHEN authority.must_cancel THEN 'CANCEL_PENDING'
                 WHEN authority.may_send THEN delivery.state ELSE 'FAILED' END,
    reason = CASE WHEN NOT authority.eligible THEN 'ACCESS_REVOKED' ELSE delivery.reason END,
    poll_after = clock_timestamp() + CASE WHEN authority.may_claim THEN interval '750 milliseconds' ELSE interval '5 seconds' END
FROM authority
WHERE delivery.ref = authority.ref
RETURNING delivery.ref, authority.session_ref, delivery.native_id,
          CASE WHEN authority.must_cancel THEN 'CANCEL_PENDING' ELSE authority.mode END,
          CASE WHEN authority.mode = 'QUEUE' THEN 'QUEUE' ELSE 'STEER' END,
          CASE WHEN authority.may_send THEN authority.content ELSE '' END,
          CASE WHEN authority.may_claim THEN delivery.claim_token ELSE '' END,
          (delivery.state IN ('WAIT_STEP', 'WAIT_TASK') OR delivery.readback_only),
          authority.message_id::text, authority.may_send,
          (authority.previous_state <> delivery.state OR authority.previous_reason <> delivery.reason),
          CASE WHEN authority.may_send THEN COALESCE(authority.attachment_set_id::text, '') ELSE '' END,
          authority.actor_id::text, COALESCE(authority.project_id::text, ''), authority.had_claim,
          authority.has_cancel_writer, delivery.readback_only
