-- name: provider_verification_start :one
INSERT INTO control_plane.provider_account_verifications
    (ref, organization_id, provider_account_id, account_version, provider_credential_revision_id,
     requested_by, probe_model_id, probe_configuration_digest)
SELECT @verification_ref, account.organization_id, account.id, account.version, account.current_credential_revision_id,
       @actor_id::uuid, @probe_model_id, CASE WHEN @probe_model_id = '' THEN '' ELSE definition.capabilities->>'configurationDigest' END
FROM control_plane.provider_accounts account
JOIN control_plane.provider_definitions definition ON definition.stable_key = account.definition_key
WHERE account.organization_id = @organization_id::uuid AND account.id = @account_id::uuid
  AND account.enabled AND account.state = 'AUTHORIZED' AND account.current_credential_revision_id IS NOT NULL
  AND definition.enabled AND account.definition_key = ANY(@provider_definitions::text[])
  AND (@probe_model_id = '' OR (
      definition.capabilities->>'configurationDigest' = ANY(@probe_digests::text[])
      AND (definition.capabilities#>'{modelProvider,models}' @> jsonb_build_array(jsonb_build_object('id', @probe_model_id::text))
        OR (definition.capabilities#>>'{modelProvider,base_url}' LIKE 'http://%'
            AND definition.capabilities#>'{modelProvider,models}' = '[]'::jsonb
            AND definition.capabilities#>>'{modelProvider,route_kind}' = 'DIRECT'))
  ))
  AND NOT EXISTS (SELECT 1 FROM control_plane.provider_authorization_attempts attempt
       WHERE attempt.provider_account_id = account.id AND attempt.organization_id = account.organization_id
         AND attempt.state = 'AUTHORIZED' AND attempt.method <> 'API_KEY')
  AND NOT EXISTS (SELECT 1 FROM control_plane.provider_account_verifications pending
                  WHERE pending.provider_account_id = account.id AND pending.state = 'PENDING')
RETURNING id::text;
