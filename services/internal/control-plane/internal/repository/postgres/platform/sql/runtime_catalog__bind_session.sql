-- name: runtime_catalog__bind_session :exec
INSERT INTO control_plane.session_model_catalog_bindings
  (session_id, organization_id, provider_account_id, provider_account_policy_id,
   catalog_revision, catalog_digest, models, first_turn, fixed_profile, fixed_model, user_selected)
SELECT session.id, session.organization_id, account.id, policy.id, $4, $5, $6::jsonb,
       session.next_turn_number, NULLIF($8,''), NULLIF($9,''), $10::boolean
FROM control_plane.sessions session
JOIN control_plane.provider_accounts account ON account.ref=$7 AND account.organization_id=session.organization_id
JOIN control_plane.agents agent ON agent.organization_id=session.organization_id AND agent.ref=$3
JOIN control_plane.agent_runtime_config_versions config ON config.id=agent.current_runtime_config_id
JOIN control_plane.provider_account_policy_versions policy ON policy.id=config.provider_account_policy_id AND policy.organization_id=session.organization_id
WHERE session.id=$1::uuid AND session.organization_id=$2::uuid
  AND (session.next_turn_number>1 OR account.id=session.provider_account_id)
  AND (NOT $10::boolean OR (session.target_type='AGENT' AND session.target_ref=agent.ref
      AND session.project_id=agent.project_id AND session.created_by=NULLIF($11,'')::uuid
      AND account.personal_owner_subject_id IS NULL AND policy.mode='FIXED'
      AND EXISTS (SELECT 1 FROM control_plane.provider_accounts origin
                  WHERE origin.id=session.provider_account_id AND origin.organization_id=session.organization_id
                    AND origin.personal_owner_subject_id IS NULL)));
