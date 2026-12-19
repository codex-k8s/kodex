-- name: repository_bootstrap_list_project_default_environments :many
-- Новая версия должна наследовать настройки закреплённой версии, даже когда
-- текущая версия опубликована позднее с другой политикой или другим образом.
SELECT environment.organization_id::text, environment.project_id::text, agent.id::text,
       environment.id::text, environment.ref, source.id::text,
       actor.id::text, organization.ref, project.ref
FROM control_plane.runtime_environment_sets environment
JOIN control_plane.organizations organization ON organization.id = environment.organization_id
JOIN control_plane.projects project
  ON project.id = environment.project_id AND project.organization_id = environment.organization_id
JOIN control_plane.runtime_environment_versions source
  ON source.environment_set_id = environment.id AND source.organization_id = environment.organization_id
JOIN control_plane.image_artifacts artifact
  ON artifact.id = source.role_image_artifact_id
 AND artifact.organization_id = environment.organization_id AND artifact.project_id = project.id
JOIN control_plane.role_image_recipes recipe
  ON recipe.id = artifact.recipe_id AND recipe.scope_kind='PROJECT'
 AND recipe.organization_id = environment.organization_id AND recipe.project_id = project.id
JOIN control_plane.image_artifacts active
  ON active.id=recipe.active_image_artifact_id AND active.recipe_id=recipe.id
 AND active.organization_id=recipe.organization_id AND active.project_id=recipe.project_id
 AND active.signature_identity='platform-owned-bootstrap'
 AND active.recipe_generation=recipe.generation AND active.spec_sha256=recipe.spec_sha256
 AND active.admission_state='ACCEPTED' AND active.promotion_state='PROMOTED'
JOIN control_plane.subjects actor
  ON actor.organization_id = environment.organization_id AND actor.ref = 'sys_platform'
 AND actor.issuer = 'kodex-system' AND actor.active
JOIN LATERAL (
    SELECT candidate.id
    FROM control_plane.agents candidate
    WHERE candidate.organization_id = environment.organization_id AND candidate.project_id = project.id
      AND candidate.role_definition_id = recipe.role_definition_id
    ORDER BY candidate.id
    LIMIT 1
) agent ON true
WHERE project.lifecycle='ACTIVE' AND environment.scope_kind='PROJECT' AND environment.state='ACTIVE'
  AND artifact.signature_identity='platform-owned-bootstrap' AND artifact.scope_kind='PROJECT'
  AND artifact.admission_state='ACCEPTED' AND artifact.promotion_state='PROMOTED'
  -- Тот же манифест может быть установлен с новым контрактом. Старая
  -- реплика не вправе откатывать опубликованный контракт или политику.
  AND greatest(artifact.policy_revision,active.policy_revision,recipe.policy_revision) <= @policy_revision
  AND greatest(artifact.role_runtime_contract_revision,active.role_runtime_contract_revision,
               recipe.role_runtime_contract_revision) <= @contract_revision
  AND (artifact.manifest_digest <> @default_image_digest
       OR artifact.role_runtime_contract_revision <> @contract_revision
       OR artifact.role_runtime_contract_sha256 <> @contract_sha256)
  AND recipe.name='i18n:SYSTEM_BASE_ROLE_IMAGE' AND recipe.state='ACTIVE'
  AND (source.id=environment.current_version_id OR EXISTS (
      SELECT 1 FROM control_plane.agent_runtime_environment_bindings binding
      WHERE binding.environment_set_id=environment.id AND binding.organization_id=environment.organization_id
        AND binding.environment_version_id=source.id
  ))
ORDER BY environment.id, source.version_number
FOR UPDATE OF environment, recipe;
