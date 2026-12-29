-- name: interaction__retire_stale :exec
-- Без внешней отправки отменяем только непринятые задания. После выдачи
-- аренды итог неизвестен, поэтому повторная отправка запрещена.
WITH stale AS (
    SELECT d.id
    FROM control_plane.interaction_deliveries d
    JOIN control_plane.integration_connections c ON c.organization_id=d.organization_id AND c.id=d.connection_id
    JOIN control_plane.integration_grants g ON g.organization_id=c.organization_id AND g.connection_id=c.id AND g.id=d.grant_id
    WHERE d.organization_id=@organization_id::uuid AND c.definition_key='mattermost'
      AND (@connection_ref::text='' OR c.ref=@connection_ref)
      AND (@grant_ref::text='' OR g.ref=@grant_ref)
      AND d.capability_key IN ('mattermost.acknowledgements','mattermost.gate_decisions')
      AND (d.state IN ('DUE','FAILED','CLAIMED') OR (
           d.capability_key='mattermost.acknowledgements' AND NOT c.enabled AND NOT g.enabled
           AND d.state='UNKNOWN_OUTCOME' AND d.completed_at IS NULL
           AND d.lease_ref IS NULL AND d.fence_digest IS NULL AND d.lease_expires_at IS NULL AND d.workload_instance IS NULL
      ))
      AND (NOT c.enabled OR c.lifecycle_state<>'ACTIVE' OR NOT g.enabled
           OR g.definition_version<>c.definition_version OR g.definition_digest<>c.definition_digest
           OR (d.capability_key='mattermost.acknowledgements' AND NOT EXISTS (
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
           )))
    ORDER BY d.id
    LIMIT CASE WHEN @connection_ref='' AND @grant_ref='' THEN 50 END
    FOR UPDATE OF d
)
UPDATE control_plane.interaction_deliveries d
SET state=CASE WHEN d.state IN ('CLAIMED','UNKNOWN_OUTCOME') THEN 'UNKNOWN_OUTCOME' ELSE 'CANCELLED' END,
    available_at=GREATEST(d.available_at,d.lease_expires_at),
    safe_error_code=CASE WHEN d.state='UNKNOWN_OUTCOME' THEN d.safe_error_code WHEN d.state='CLAIMED' THEN 'INTERACTION_OUTCOME_UNKNOWN' ELSE 'INTERACTION_AUTHORITY_CHANGED' END,
    lease_ref=NULL,fence_digest=NULL,lease_expires_at=NULL,workload_instance=NULL,
    completed_at=clock_timestamp(),updated_at=clock_timestamp(),version=d.version+1
FROM stale WHERE d.id=stale.id;
