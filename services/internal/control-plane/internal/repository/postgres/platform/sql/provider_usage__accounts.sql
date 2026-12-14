-- name: provider_usage__accounts :many
SELECT account.ref,account.version,account.definition_key,account.state,account.enabled,
 definition.enabled,COALESCE(credential.id::text,''),
 credential.observed_at,account.max_concurrent_executions,
 control_plane.provider_account_active_executions(account.organization_id,account.id),
 observed.observation_ref,observed.observed_at,observed.expires_at,observed.state,
 observed.source,observed.failure,observed.content_digest,
 CASE WHEN @include_models::boolean THEN observed.models ELSE '[]'::jsonb END,
 transaction_timestamp(),jsonb_build_object('definition',definition.stable_key,
 'organization',account.organization_id,'account',account.ref,'content',observed.content_digest)::text,
 observed.remote_observed_at,observed.remote_expires_at
FROM control_plane.provider_accounts account
JOIN control_plane.provider_definitions definition ON definition.stable_key=account.definition_key
LEFT JOIN control_plane.provider_credential_revisions credential ON credential.id=account.current_credential_revision_id
 AND credential.organization_id=account.organization_id AND credential.provider_account_id=account.id
CROSS JOIN LATERAL control_plane.provider_effective_model_catalog(
    account.organization_id, account.id, account.version, account.catalog_authority_version,
    account.current_credential_revision_id, COALESCE(definition.capabilities->>'configurationDigest', '')
) observed
WHERE account.organization_id=@organization_id::uuid
 AND (@personal_owner::text IS NULL OR COALESCE(account.personal_owner_subject_id::text,'')=@personal_owner)
 AND (cardinality(@account_refs::text[])=0 OR account.ref=ANY(@account_refs::text[]))
ORDER BY account.ref LIMIT 4097;
