-- name: launch_image__targets :many
-- Нельзя выбирать будущий рецепт только по роли сотрудника. Используется
-- точный ранее допущенный образ закреплённой версии и его опубликованный исходник.
SELECT agent.ref, revision.id::text, recipe.ref, recipe.generation, recipe.spec_sha256,
       revision.ref, publisher.ref, version.ref, binding.ref, artifact.ref
FROM control_plane.agents agent
JOIN control_plane.agent_runtime_environment_bindings binding
  ON binding.agent_id=agent.id AND binding.organization_id=agent.organization_id
JOIN control_plane.runtime_environment_sets environment
  ON environment.organization_id=agent.organization_id AND environment.id=binding.environment_set_id
 AND environment.project_id=agent.project_id AND environment.state='ACTIVE' AND environment.scope_kind='PROJECT'
JOIN control_plane.runtime_environment_versions version ON version.id=binding.environment_version_id
 AND version.environment_set_id=environment.id AND version.organization_id=agent.organization_id
JOIN control_plane.image_artifacts artifact ON artifact.id=version.role_image_artifact_id
 AND artifact.organization_id=agent.organization_id AND artifact.project_id=agent.project_id
 AND artifact.scope_kind='PROJECT' AND artifact.admission_state='ACCEPTED'
 AND artifact.promotion_state='PROMOTED' AND artifact.promoted_reference<>'' AND artifact.promoted_at IS NOT NULL
 AND artifact.signature_identity<>'' AND artifact.signature_identity<>'platform-owned-bootstrap'
 AND artifact.admission_receipt_sha256<>'' AND artifact.promotion_readback_sha256<>''
JOIN control_plane.role_image_promotion_requests previous
  ON previous.id=artifact.promotion_request_id AND previous.image_artifact_id=artifact.id
 AND previous.organization_id=artifact.organization_id AND previous.project_id=artifact.project_id
 AND previous.recipe_id=artifact.recipe_id AND previous.state='PROMOTED'
 AND previous.manifest_digest=artifact.manifest_digest AND previous.expected_provenance_sha256=artifact.provenance_sha256
JOIN control_plane.subjects publisher ON publisher.id=previous.requested_by AND publisher.active
 AND publisher.organization_id=agent.organization_id
JOIN control_plane.role_image_recipes recipe ON recipe.id=artifact.recipe_id
 AND recipe.organization_id=agent.organization_id AND recipe.project_id=agent.project_id
 AND recipe.scope_kind='PROJECT' AND recipe.state='ACTIVE'
 AND recipe.generation=artifact.recipe_generation AND recipe.spec_sha256=artifact.spec_sha256
 AND recipe.specification=artifact.specification
 AND recipe.specification->>'BaseImageDigest'=@base_digest AND @base_digest<>''
JOIN control_plane.managed_role_image_recipes owner ON owner.recipe_id=recipe.id AND owner.organization_id=recipe.organization_id
JOIN control_plane.managed_role_image_revisions mapping ON mapping.configuration_set_id=owner.configuration_set_id
 AND mapping.recipe_generation=recipe.generation
JOIN control_plane.managed_configuration_revisions revision ON revision.id=mapping.configuration_revision_id
 AND revision.organization_id=recipe.organization_id AND revision.configuration_set_id=owner.configuration_set_id
 AND revision.published_at IS NOT NULL
JOIN control_plane.managed_role_image_builds original ON original.build_id=artifact.build_id
 AND original.configuration_revision_id=revision.id
JOIN control_plane.managed_configuration_sets configuration
 ON configuration.id=revision.configuration_set_id AND configuration.organization_id=agent.organization_id
 AND configuration.current_revision_id=revision.id AND NOT configuration.archived
WHERE agent.organization_id=@organization_id::uuid AND agent.project_id=@project_id::uuid
  AND agent.ref=ANY(@agents::text[]) AND agent.enabled AND agent.state='READY'
  AND (artifact.role_runtime_contract_revision<>@contract_revision OR artifact.role_runtime_contract_sha256<>@contract_digest)
ORDER BY recipe.ref,agent.ref;
