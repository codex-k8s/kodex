-- name: repository_bootstrap_task_message_sources :many
-- Переносится только исходное назначение, автоматически созданное вместе с сотрудником.
-- Любая дополнительная версия, даже черновик, оставляет выбор издателю.
SELECT agent.organization_id::text, organization.ref, project.ref, project.id::text,
       agent.id::text, agent.ref, agent.version, author.ref, installer.id::text,
       instruction.ref, instruction.content, instruction.digest
FROM control_plane.agents agent
JOIN control_plane.organizations organization ON organization.id = agent.organization_id
JOIN control_plane.projects project ON project.organization_id = agent.organization_id
  AND project.id = agent.project_id AND project.lifecycle = 'ACTIVE'
JOIN control_plane.subjects author ON author.organization_id = agent.organization_id
  AND author.id = agent.created_by AND author.active AND author.kind = 'USER'
JOIN control_plane.subjects installer ON installer.organization_id = agent.organization_id
  AND installer.ref = 'sys_platform' AND installer.issuer = 'kodex-system'
  AND installer.active AND installer.kind = 'SERVICE'
JOIN control_plane.agent_instruction_bindings binding ON binding.organization_id = agent.organization_id
  AND binding.agent_id = agent.id AND binding.version = 1
JOIN control_plane.instruction_versions instruction ON instruction.id = binding.instruction_id
  AND instruction.organization_id = agent.organization_id AND instruction.agent_id = agent.id
  AND instruction.created_by = author.id AND instruction.version_number = 1
  AND instruction.state = 'PUBLISHED' AND instruction.published_at IS NOT NULL
  AND instruction.parent_ref IS NULL AND NOT instruction.core
WHERE agent.system_key IS NULL AND agent.state = 'READY' AND agent.enabled
  AND strpos(instruction.content, '{{task_message}}') = 0
  AND NOT EXISTS (SELECT 1 FROM control_plane.instruction_versions other
                  WHERE other.agent_id = agent.id AND other.id <> instruction.id)
  AND NOT EXISTS (SELECT 1 FROM control_plane.project_assistant_profiles profile
                  WHERE profile.agent_id = agent.id)
  AND NOT EXISTS (SELECT 1 FROM control_plane.managed_configuration_bindings managed
                  WHERE managed.organization_id = agent.organization_id AND managed.project_id = agent.project_id
                    AND managed.configuration_kind = 'PROMPT_TEMPLATE'
                    AND managed.consumer_kind = 'AGENT' AND managed.consumer_ref = agent.ref)
  AND NOT EXISTS (SELECT 1 FROM control_plane.sessions session
                  WHERE session.organization_id = agent.organization_id AND session.project_id = project.id
                    AND session.state = 'ACTIVE' AND session.target_type = 'AGENT' AND session.target_ref = agent.ref)
  AND NOT EXISTS (SELECT 1 FROM control_plane.run_nodes node
                  JOIN control_plane.runs run ON run.id = node.run_id AND run.organization_id = agent.organization_id
                  LEFT JOIN control_plane.sessions session ON session.id = run.session_id
                  WHERE node.organization_id = agent.organization_id AND node.agent_id = agent.id
                    AND (run.state IN ('QUEUED','RUNNING','WAITING_HUMAN','CANCELLING') OR session.state = 'ACTIVE'))
ORDER BY agent.id
FOR UPDATE OF agent, binding, instruction;
