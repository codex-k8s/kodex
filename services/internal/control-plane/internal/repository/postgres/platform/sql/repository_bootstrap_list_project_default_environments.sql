-- name: repository_bootstrap_list_project_default_environments :many
SELECT environment.organization_id::text, environment.project_id::text, agent.id::text,
       environment.id::text, environment.ref, current_version.id::text,
       current_version.version_number, actor.id::text, organization.ref, project.ref, environment.version
FROM control_plane.runtime_environment_sets environment
JOIN control_plane.organizations organization ON organization.id = environment.organization_id
JOIN control_plane.projects project
  ON project.id = environment.project_id AND project.organization_id = environment.organization_id
JOIN control_plane.runtime_environment_versions current_version
  ON current_version.id = environment.current_version_id
 AND current_version.environment_set_id = environment.id
 AND current_version.organization_id = environment.organization_id
JOIN control_plane.image_artifacts artifact
  ON artifact.id = current_version.role_image_artifact_id
 AND artifact.organization_id = environment.organization_id AND artifact.project_id = project.id
JOIN control_plane.role_image_recipes recipe
  ON recipe.id = artifact.recipe_id AND recipe.active_image_artifact_id = artifact.id
 AND recipe.organization_id = environment.organization_id AND recipe.project_id = project.id
 AND recipe.generation = artifact.recipe_generation AND recipe.spec_sha256 = artifact.spec_sha256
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
WHERE project.lifecycle = 'ACTIVE' AND environment.scope_kind = 'PROJECT' AND environment.state = 'ACTIVE'
  AND environment.name = 'i18n:DEFAULT_RUNTIME_ENVIRONMENT'
  AND environment.description = 'i18n:DEFAULT_RUNTIME_ENVIRONMENT_DESCRIPTION'
  AND artifact.signature_identity = 'platform-owned-bootstrap'
  AND artifact.admission_state = 'ACCEPTED' AND artifact.promotion_state = 'PROMOTED'
  AND artifact.manifest_digest <> @default_image_digest
  AND recipe.name = 'i18n:SYSTEM_BASE_ROLE_IMAGE' AND recipe.state = 'ACTIVE'
  AND current_version.non_secret_values = '[]'::jsonb AND current_version.secret_descriptors = '[]'::jsonb
  AND current_version.selected_tools = '[]'::jsonb AND current_version.managed_workspace = @managed_workspace
  AND current_version.resource_policy = @resource_policy::jsonb AND current_version.volume_policy = @volume_policy::jsonb
  AND current_version.network_policy = @network_policy::jsonb
  AND current_version.kubernetes_access_profile = @kubernetes_access_profile::jsonb
  AND current_version.resources_digest = @resources_digest AND current_version.volumes_digest = @volumes_digest
  AND current_version.network_digest = @network_digest AND current_version.rbac_digest = @rbac_digest
ORDER BY environment.id
FOR UPDATE OF environment, recipe;
