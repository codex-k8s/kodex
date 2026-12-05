-- name: integration_package__bind_connection :exec
UPDATE control_plane.integration_connections
SET definition_version = $3, definition_digest = $4,
    approval_minimum_policies = CASE WHEN definition_version = $3 AND definition_digest = $4
        THEN approval_minimum_policies ELSE '{}'::jsonb END,
    credential_revision_id = NULL, broker_identity_revision_id = NULL, credential_materialization_ref = NULL,
    masked_credentials_state = CASE WHEN $5::boolean THEN 'NOT_CONFIGURED' ELSE 'CONFIGURED' END,
    state = CASE WHEN enabled THEN 'NOT_CONNECTED' ELSE 'DISABLED' END,
    last_test_summary = '', last_tested_at = NULL,
    version = version + 1, updated_at = clock_timestamp()
WHERE organization_id = $1::uuid AND ref = $2 AND lifecycle_state = 'ACTIVE';
