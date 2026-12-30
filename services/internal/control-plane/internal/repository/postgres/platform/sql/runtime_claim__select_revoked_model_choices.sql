-- name: runtime_claim__select_revoked_model_choices :many
-- Допуск обычной выдачи требует действующих реквизитов. После их отзыва
-- принятый выбор нужно завершить, даже если исполнитель ещё не получал ход.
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
WHERE node.organization_id = @organization_id::uuid
  AND node.type = 'AGENT_EXECUTION' AND node.state = 'QUEUED'
  AND run.target_type = 'AGENT' AND run.source = 'CONTROL_CENTER' AND run.state IN ('QUEUED','RUNNING')
  AND turn.state = 'QUEUED'
  AND (NOT account.enabled OR account.state <> 'AUTHORIZED' OR account.current_credential_revision_id IS NULL)
ORDER BY node.created_at, node.id
FOR UPDATE OF node, run SKIP LOCKED
FOR SHARE OF account SKIP LOCKED
LIMIT @limit;
