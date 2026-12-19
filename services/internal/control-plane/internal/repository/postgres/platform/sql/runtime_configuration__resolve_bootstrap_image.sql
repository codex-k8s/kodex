-- name: runtime_configuration__resolve_bootstrap_image :one
SELECT artifact.id::text,
       artifact.ref,
       recipe.ref,
       artifact.recipe_generation,
       artifact.promoted_reference,
       artifact.manifest_digest
FROM control_plane.runtime_environment_sets environment
JOIN control_plane.runtime_environment_versions version
  ON version.id = environment.current_version_id
JOIN control_plane.image_artifacts artifact
  ON artifact.id = version.role_image_artifact_id
JOIN control_plane.role_image_recipes recipe
  ON recipe.id = artifact.recipe_id
WHERE environment.organization_id = @organization_id::uuid
  AND environment.project_id IS NOT DISTINCT FROM NULLIF(@project_id, '')::uuid
  AND environment.name = 'i18n:DEFAULT_RUNTIME_ENVIRONMENT'
  AND environment.state = 'ACTIVE'
  AND recipe.project_id IS NOT DISTINCT FROM environment.project_id
  AND artifact.project_id IS NOT DISTINCT FROM environment.project_id
  AND recipe.organization_id = environment.organization_id
  AND artifact.organization_id = environment.organization_id
  AND version.organization_id = environment.organization_id
  AND recipe.state = 'ACTIVE' AND recipe.name = 'i18n:SYSTEM_BASE_ROLE_IMAGE'
  AND artifact.signature_identity = 'platform-owned-bootstrap'
  AND recipe.active_image_artifact_id = artifact.id AND recipe.generation=artifact.recipe_generation
  AND recipe.spec_sha256 = artifact.spec_sha256
  AND artifact.role_runtime_contract_revision=@contract_revision
  AND artifact.role_runtime_contract_sha256=@contract_sha256
  AND artifact.admission_state = 'ACCEPTED'
  AND artifact.promotion_state = 'PROMOTED'
  AND artifact.promoted_reference = @default_image_reference
  AND artifact.manifest_digest = @default_image_digest
LIMIT 1
