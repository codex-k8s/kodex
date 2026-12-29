-- name: runtime_configuration__validate_accounts :one
SELECT profile.provider,
       profile.model,
       profile.runtime_revision,
       count(DISTINCT account.ref)::integer
FROM control_plane.selectable_runtime_profiles($1::uuid, $4::uuid) profile
LEFT JOIN control_plane.provider_definitions definition ON definition.stable_key = profile.provider
LEFT JOIN control_plane.provider_accounts account
  ON account.definition_key = definition.stable_key
 AND account.organization_id = $1::uuid
 AND account.ref = ANY($3::text[])
 AND account.state = 'AUTHORIZED'
 AND account.enabled
 AND account.personal_owner_subject_id IS NULL
 AND account.current_credential_revision_id IS NOT NULL
 AND (COALESCE(definition.capabilities#>>'{modelProvider,base_url}', '') NOT LIKE 'http://%'
      OR control_plane.catalog_resource_visible(account.organization_id, $4::uuid, 'provider.account.view',
             'PROVIDER_ACCOUNT', account.id, NULL, account.created_by, '{}'::jsonb, transaction_timestamp()))
WHERE profile.stable_key = $2
GROUP BY profile.provider, profile.model, profile.runtime_revision;
