-- name: interaction_claim_deliveries :many
WITH expired AS (
    UPDATE control_plane.interaction_deliveries
    SET state = 'UNKNOWN_OUTCOME',
        lease_ref = NULL,
        fence_digest = NULL,
        workload_instance = NULL,
        lease_expires_at = NULL,
        available_at = clock_timestamp(),
        safe_error_code = 'INTERACTION_OUTCOME_UNKNOWN',
        version = version + 1,
        updated_at = clock_timestamp()
    WHERE organization_id = @organization_id::uuid
      AND state = 'CLAIMED'
      AND capability_key NOT IN ('telegram.notifications','mattermost.subscription_notifications')
      AND lease_expires_at <= clock_timestamp()
    RETURNING id
), candidates AS (
    SELECT d.id, gen_random_uuid()::text AS fence
    FROM control_plane.interaction_deliveries d
    JOIN control_plane.integration_connections c ON c.id = d.connection_id
    JOIN control_plane.integration_credential_revisions credential_revision ON credential_revision.id=c.credential_revision_id
      AND credential_revision.organization_id=c.organization_id AND credential_revision.connection_id=c.id
    JOIN control_plane.integration_grants g ON g.id = d.grant_id
    LEFT JOIN control_plane.owner_gates gate ON gate.id = d.gate_id
    LEFT JOIN control_plane.owner_gates approval ON approval.id = d.approval_gate_id
    WHERE d.organization_id = @organization_id::uuid
      AND d.state IN ('DUE', 'FAILED')
      AND d.capability_key NOT IN ('telegram.notifications','mattermost.subscription_notifications')
      AND d.attempt < d.execution_max_attempts
      AND d.available_at <= clock_timestamp()
      AND c.enabled
      AND c.organization_id=d.organization_id AND c.lifecycle_state='ACTIVE'
      AND c.state IN ('CONNECTED', 'DEGRADED')
      AND g.enabled
      AND g.organization_id=c.organization_id AND g.connection_id=c.id
      AND g.definition_version=c.definition_version AND g.definition_digest=c.definition_digest
      AND (d.capability_key NOT IN ('mattermost.notifications','mattermost.result_mirror') OR
          (approval.organization_id=d.organization_id AND approval.state='APPROVED'
           AND d.connection_version=c.version AND d.definition_version=c.definition_version
           AND d.definition_digest=c.definition_digest))
      AND (d.capability_key<>'mattermost.acknowledgements' OR EXISTS (
          SELECT 1 FROM control_plane.interaction_message_receipts receipt
          JOIN control_plane.interaction_identities identity ON identity.id=receipt.identity_id
          JOIN control_plane.subjects subject ON subject.id=receipt.subject_id AND subject.organization_id=c.organization_id
          JOIN control_plane.memberships membership ON membership.subject_id=subject.id
            AND membership.organization_id=subject.organization_id AND membership.project_id IS NULL AND membership.active
          WHERE receipt.id=d.acceptance_receipt_id AND receipt.organization_id=c.organization_id AND receipt.connection_id=c.id
            AND receipt.grant_id=g.id AND receipt.project_id=d.project_id AND receipt.root_run_id=d.root_run_id
            AND receipt.external_user_digest=identity.external_user_digest AND receipt.external_root_post_ref=d.target_root_post_ref
            AND receipt.external_team_ref=d.external_team_ref AND receipt.external_channel_ref=d.external_channel_ref
            AND identity.organization_id=c.organization_id AND identity.subject_id=subject.id
            AND identity.state='ACTIVE' AND subject.active AND subject.kind='USER'
            AND identity.connection_id=c.id AND identity.connection_version=c.version
            AND identity.external_team_ref=d.external_team_ref AND identity.external_channel_ref=d.external_channel_ref
      ))
      AND (d.gate_id IS NULL OR gate.state = 'OPEN')
      AND (SELECT count(*) FROM expired) >= 0
    ORDER BY d.available_at, d.created_at
    FOR UPDATE OF c,g,d SKIP LOCKED
    LIMIT @claim_limit
), claimed AS (
    UPDATE control_plane.interaction_deliveries d
    SET state = 'CLAIMED',
        attempt = d.attempt + 1,
        generation = d.generation + 1,
        lease_ref = 'idl_' || replace(gen_random_uuid()::text, '-', ''),
        fence_digest = encode(digest(candidate.fence, 'sha256'), 'hex'),
        workload_instance = @workload_instance,
        lease_expires_at = clock_timestamp() + interval '45 seconds',
        safe_error_code = '',
        version = d.version + 1,
        updated_at = clock_timestamp()
    FROM candidates candidate
    WHERE d.id = candidate.id
    RETURNING d.*, candidate.fence
)
SELECT
    claimed.ref,
    c.ref,
    COALESCE(c.credential_materialization_ref, credential_revision.ref),
    c.public_configuration->>'base_url',
    c.public_configuration->>'team_name',
    c.public_configuration->>'channel_name',
    project.language,
    claimed.capability_key,
    claimed.message_key,
    -- В очереди до обновления могли сохраниться заголовок и ещё не согласованный результат.
    CASE WHEN claimed.capability_key='mattermost.gate_decisions'
         THEN jsonb_build_object('title', 'Control Center', 'context', gate.ref, 'gateRef', gate.ref)
         WHEN claimed.capability_key='mattermost.notifications'
         THEN jsonb_build_object('title',claimed.template_data->'title','state',claimed.template_data->'state')
         WHEN claimed.capability_key='mattermost.result_mirror'
         THEN jsonb_build_object('title',claimed.template_data->'title','result',claimed.template_data->'result')
         ELSE claimed.template_data END,
    claimed.lease_ref,
    claimed.fence,
    claimed.generation,
    claimed.lease_expires_at,
    COALESCE(gate.ref,''),COALESCE(gate.version,0),run.ref,
    claimed.external_team_ref,claimed.external_channel_ref,claimed.target_root_post_ref,COALESCE(receipt.ref,''),
    credential_revision.ref,credential_revision.revision,credential_revision.secret_ref,credential_revision.secret_uid::text,
    credential_revision.secret_resource_version,credential_revision.content_sha256,credential_revision.created_at,
    g.capability_key,COALESCE(approval.ref,''),COALESCE(approval.version,0)
FROM claimed
JOIN control_plane.integration_connections c ON c.id = claimed.connection_id
JOIN control_plane.integration_credential_revisions credential_revision
  ON credential_revision.id = c.credential_revision_id
 AND credential_revision.organization_id=c.organization_id AND credential_revision.connection_id=c.id
JOIN control_plane.projects project ON project.id = claimed.project_id
JOIN control_plane.runs run ON run.id=claimed.root_run_id
LEFT JOIN control_plane.owner_gates gate ON gate.id=claimed.gate_id
LEFT JOIN control_plane.interaction_message_receipts receipt ON receipt.id=claimed.acceptance_receipt_id
JOIN control_plane.integration_grants g ON g.id=claimed.grant_id
LEFT JOIN control_plane.owner_gates approval ON approval.id=claimed.approval_gate_id
ORDER BY claimed.created_at
