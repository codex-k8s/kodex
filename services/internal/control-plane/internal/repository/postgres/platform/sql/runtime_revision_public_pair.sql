-- name: runtime_revision_public_pair :many
WITH current_revision AS (
    SELECT revision.id, revision.organization_id, revision.project_id,
           revision.session_id, revision.created_at, revision.ref
    FROM control_plane.runtime_revisions revision
    JOIN control_plane.runs run ON run.id = revision.run_id
    WHERE revision.organization_id = @organization_id::uuid
      AND run.ref = @run_ref
      AND (@revision_ref = '' OR revision.ref = @revision_ref)
    ORDER BY revision.created_at DESC, revision.ref DESC
    LIMIT 1
), selected AS (
    SELECT id, 0 AS ordinal FROM current_revision
    UNION ALL
    SELECT predecessor.id, 1 AS ordinal
    FROM current_revision current
    CROSS JOIN LATERAL (
        SELECT previous.id
        FROM control_plane.runtime_revisions previous
        WHERE previous.organization_id = current.organization_id
          AND previous.project_id IS NOT DISTINCT FROM current.project_id
          AND previous.session_id = current.session_id
          AND (previous.created_at, previous.ref) < (current.created_at, current.ref)
        ORDER BY previous.created_at DESC, previous.ref DESC
        LIMIT 1
    ) predecessor
)
SELECT revision.ref, revision.generation, run.ref, session.ref,
       COALESCE(turn.ref, ''), revision.attempt, revision.revision_digest, revision.created_at,
       revision.provider, revision.model, revision.runtime_profile_key, revision.runtime_profile_revision,
       COALESCE(revision.runtime_config_ref, ''), COALESCE(revision.runtime_config_version, 0), COALESCE(revision.runtime_config_digest, ''),
       COALESCE(revision.provider_policy_ref, ''), COALESCE(revision.provider_policy_version, 0), COALESCE(revision.provider_policy_digest, ''),
       COALESCE(revision.config_overlay_ref, ''), COALESCE(revision.config_overlay_version, 0), COALESCE(revision.config_overlay_digest, ''),
       COALESCE(revision.runtime_environment_ref, ''), COALESCE(revision.runtime_environment_version, 0), COALESCE(revision.runtime_environment_digest, ''),
       COALESCE(revision.environment_binding_ref, ''), COALESCE(revision.environment_binding_version, 0), COALESCE(revision.environment_binding_digest, ''),
       revision.instruction_ref, revision.instruction_digest, revision.integration_grants_digest,
       revision.image_manifest_digest,
       COALESCE(account.ref, ''), COALESCE(account.definition_key, ''),
       CASE
         WHEN policy.mode = 'PERSONAL' AND account.personal_owner_subject_id IS NOT NULL THEN 'PERSONAL'
         WHEN account.personal_owner_subject_id IS NOT NULL THEN ''
         WHEN policy.mode = 'FIXED' AND binding.user_selected
           AND binding.fixed_model=revision.model AND binding.fixed_profile=revision.runtime_profile_key THEN 'USER_CHOICE'
         WHEN policy.mode = 'FIXED' AND EXISTS (
           SELECT 1 FROM jsonb_array_elements(policy.account_candidates) candidate
           WHERE candidate->>'accountRef'=account.ref AND candidate->>'model'=revision.model
             AND candidate->>'runtimeProfileRef'=revision.runtime_profile_key
             AND candidate->>'providerDefinitionKey'=account.definition_key
             AND candidate->>'selectionMode' IS DISTINCT FROM 'MANUAL'
         ) THEN 'PRIMARY_UNAVAILABLE'
         WHEN policy.mode = 'FIXED' AND policy.account_candidates->0->>'accountRef' = account.ref THEN 'PRIMARY'
         WHEN policy.mode IN ('WEIGHTED', 'LEAST_USED') AND EXISTS (
           SELECT 1 FROM jsonb_array_elements(policy.account_candidates) candidate
           WHERE candidate->>'accountRef' = account.ref
         ) THEN policy.mode
         ELSE ''
       END
FROM selected
JOIN control_plane.runtime_revisions revision ON revision.id = selected.id
JOIN control_plane.runs run ON run.id = revision.run_id
JOIN control_plane.sessions session ON session.id = revision.session_id
LEFT JOIN control_plane.session_turns turn ON turn.id = revision.turn_id
LEFT JOIN LATERAL control_plane.session_model_binding(session.organization_id, session.id, COALESCE(turn.turn_number,1)) binding
  ON binding.organization_id = revision.organization_id AND binding.session_id = revision.session_id
 AND binding.provider_account_id = revision.provider_account_id
LEFT JOIN control_plane.provider_accounts account
  ON account.id = binding.provider_account_id AND account.organization_id = binding.organization_id
 AND account.ref = revision.provider_account_ref
LEFT JOIN control_plane.provider_account_policy_versions policy
  ON policy.id = binding.provider_account_policy_id AND policy.organization_id = binding.organization_id
 AND policy.agent_id = revision.agent_id
ORDER BY selected.ordinal;
