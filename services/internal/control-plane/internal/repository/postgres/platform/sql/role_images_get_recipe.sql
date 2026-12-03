-- name: role_images_get_recipe :one
SELECT recipe.id::text, recipe.ref, COALESCE(project.ref, ''), COALESCE(role.ref, ''), recipe.name, recipe.state,
       recipe.specification, recipe.generation, recipe.spec_sha256,
       recipe.policy_revision, recipe.policy_sha256,
       recipe.role_runtime_contract_revision, recipe.role_runtime_contract_sha256,
       COALESCE(artifact.ref, ''), COALESCE(artifact.promoted_reference, ''),
       recipe.version, recipe.created_at, recipe.updated_at, recipe.scope_kind, (SELECT ref FROM control_plane.organizations WHERE id = recipe.organization_id)
FROM control_plane.role_image_recipes recipe
LEFT JOIN control_plane.projects project ON project.id = recipe.project_id
LEFT JOIN control_plane.role_definitions role ON role.id = recipe.role_definition_id AND role.organization_id = recipe.organization_id
LEFT JOIN control_plane.image_artifacts artifact ON artifact.id = recipe.active_image_artifact_id
WHERE recipe.organization_id = $1::uuid
  AND recipe.ref = $2
