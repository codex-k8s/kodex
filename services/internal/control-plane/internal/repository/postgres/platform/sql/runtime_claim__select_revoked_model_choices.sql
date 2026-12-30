-- name: runtime_claim__select_revoked_model_choices :many
-- Обычная выборка пропускает выбор без общих реквизитов или политики FIXED.
-- Ожидание решения и завершения действия сохраняем и после утраты исполнителя.
SELECT node.id::text, run.id::text, run.ref, project.id::text, project.ref
FROM control_plane.run_nodes node
JOIN control_plane.runs run ON run.id = node.run_id AND run.organization_id = node.organization_id
    AND run.root_run_id = run.id AND node.root_run_id = run.id
JOIN control_plane.projects project ON project.id = run.project_id AND project.organization_id = run.organization_id
JOIN control_plane.sessions session ON session.id = run.session_id AND session.organization_id = run.organization_id
    AND session.project_id = project.id AND session.created_by = run.initiated_by
    AND session.target_type = 'AGENT' AND session.target_ref = run.target_ref
JOIN control_plane.session_turns turn ON turn.id = node.turn_id AND turn.organization_id = run.organization_id
    AND turn.run_id = run.id AND turn.session_id = session.id
JOIN LATERAL control_plane.session_model_binding(session.organization_id, session.id, turn.turn_number) choice
    ON choice.user_selected
JOIN control_plane.provider_accounts account ON account.id = choice.provider_account_id
    AND account.organization_id = run.organization_id
JOIN control_plane.agents agent ON agent.id = node.agent_id AND agent.organization_id = run.organization_id
    AND agent.project_id = project.id AND agent.ref = run.target_ref
JOIN control_plane.agent_runtime_config_versions config ON config.id = agent.current_runtime_config_id
    AND config.organization_id = run.organization_id AND config.agent_id = agent.id
JOIN control_plane.provider_account_policy_versions policy ON policy.id = config.provider_account_policy_id
    AND policy.organization_id = run.organization_id AND policy.agent_id = agent.id
WHERE node.organization_id = @organization_id::uuid
  AND node.type = 'AGENT_EXECUTION' AND node.state = 'QUEUED'
  AND run.target_type = 'AGENT' AND run.source = 'CONTROL_CENTER' AND run.state IN ('QUEUED','RUNNING')
  AND turn.state IN ('QUEUED','RUNNING')
  AND (policy.mode <> 'FIXED' OR NOT account.enabled OR account.state <> 'AUTHORIZED'
      OR account.current_credential_revision_id IS NULL OR NOT EXISTS (
          SELECT 1 FROM control_plane.runtime_profiles profile
          WHERE profile.stable_key = choice.fixed_profile AND profile.provider = account.definition_key
      ))
  AND NOT EXISTS (
      SELECT 1 FROM control_plane.owner_gates gate
      WHERE gate.organization_id = run.organization_id AND gate.root_run_id = run.id AND gate.state = 'OPEN'
  )
  AND NOT EXISTS (
      SELECT 1 FROM control_plane.runs member
      WHERE member.organization_id = run.organization_id AND member.root_run_id = run.id
        AND (EXISTS (
            SELECT 1 FROM control_plane.runtime_leases lease
            WHERE lease.organization_id = run.organization_id AND lease.run_id = member.id AND lease.state = 'CLAIMED'
        ) OR EXISTS (
            SELECT 1 FROM control_plane.integration_invocations pending
            WHERE pending.organization_id = run.organization_id AND pending.run_id = member.id
              AND pending.risk <> 'READ' AND pending.state IN ('WAITING_APPROVAL','READY','RUNNING','UNKNOWN_OUTCOME')
        ) OR EXISTS (
            SELECT 1 FROM control_plane.repository_bundle_publications pending
            WHERE pending.organization_id = run.organization_id AND pending.origin_run_id = member.id
              AND pending.state IN ('WAITING_APPROVAL','QUEUED','CLAIMED','EFFECT_STARTED','UNKNOWN_OUTCOME')
        ))
  )
ORDER BY node.created_at, node.id
FOR UPDATE OF node, run SKIP LOCKED
FOR SHARE OF account, agent SKIP LOCKED
LIMIT @limit;
