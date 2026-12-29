-- name: mvp_list_model_capabilities :many
SELECT definition.stable_key, account.ref,
       observed.models,
       CASE
         WHEN NOT definition.enabled THEN 'PROVIDER_DISABLED'
         WHEN NOT account.enabled OR account.state = 'DISABLED' THEN 'PROVIDER_ACCOUNT_DISABLED'
         WHEN account.state = 'REAUTHORIZATION_REQUIRED' THEN 'PROVIDER_ACCOUNT_REAUTHORIZATION_REQUIRED'
         WHEN account.state = 'REVOKED' THEN 'PROVIDER_ACCOUNT_REVOKED'
         WHEN account.state <> 'AUTHORIZED' THEN 'PROVIDER_ACCOUNT_AUTHORIZATION_PENDING'
         WHEN current_credential.id IS NULL THEN 'PROVIDER_ACCOUNT_CREDENTIAL_MISSING'
         WHEN observed.state = 'PENDING' THEN 'MODEL_CATALOG_PENDING'
         WHEN observed.state = 'FAILED' THEN 'MODEL_CATALOG_' || observed.failure
         WHEN observed.state = 'EXPIRED' THEN 'MODEL_CATALOG_EXPIRED'
         ELSE '' END,
       observed.state, observed.observed_at, observed.expires_at, observed.source, observed.failure,
       jsonb_build_object('definition', definition.stable_key,
         'organization', account.organization_id, 'account', account.ref,
         'content', observed.content_digest)::text,
       COALESCE(definition.capabilities->>'configurationDigest',''),
       ARRAY(SELECT model->>'id'
             FROM jsonb_array_elements(COALESCE(definition.capabilities#>'{modelProvider,models}', '[]'::jsonb)) model
             WHERE model ?| ARRAY['reasoning_effort', 'thinking_budget_tokens'])
FROM control_plane.provider_definitions definition
JOIN control_plane.provider_accounts account ON account.definition_key = definition.stable_key
  AND account.organization_id = @organization_id::uuid
LEFT JOIN control_plane.provider_credential_revisions current_credential ON current_credential.id = account.current_credential_revision_id
  AND current_credential.provider_account_id = account.id AND current_credential.organization_id = account.organization_id
CROSS JOIN LATERAL control_plane.provider_effective_model_catalog(
    account.organization_id, account.id, account.version, account.catalog_authority_version,
    account.current_credential_revision_id, COALESCE(definition.capabilities->>'configurationDigest', '')
) observed
WHERE (@provider_definition_key = '' OR definition.stable_key = @provider_definition_key)
  AND (@viewer_id::uuid IS NULL OR COALESCE(definition.capabilities#>>'{modelProvider,base_url}', '') NOT LIKE 'http://%'
       OR (account.state <> 'DELETED' AND account.personal_owner_subject_id IS NULL
           AND control_plane.catalog_resource_visible(account.organization_id, @viewer_id::uuid, 'provider.account.view',
                  'PROVIDER_ACCOUNT', account.id, NULL, account.created_by, '{}'::jsonb, transaction_timestamp())))
  AND ((@provider_account_ref = '' AND account.personal_owner_subject_id IS NULL)
    OR account.ref = @provider_account_ref)
ORDER BY definition.stable_key, account.ref
LIMIT 4097;
