-- name: repository_bootstrap_project_image_publish :one
-- Прежняя установка могла уже опубликовать нужную ревизию, оставив старую
-- привязку. Объединять группы с разными файлами знаний недопустимо.
WITH source AS MATERIALIZED (
    SELECT version.*, environment.current_version_id AS head_id
    FROM control_plane.runtime_environment_versions version
    JOIN control_plane.runtime_environment_sets environment ON environment.id=version.environment_set_id
      AND environment.organization_id=version.organization_id AND environment.state='ACTIVE'
    JOIN control_plane.image_artifacts image ON image.id=@image_id::uuid AND image.organization_id=environment.organization_id
      AND image.project_id=environment.project_id AND image.signature_identity='platform-owned-bootstrap'
      AND image.admission_state='ACCEPTED' AND image.promotion_state='PROMOTED'
      AND image.promoted_reference=@reference AND image.manifest_digest=@image_digest
      AND image.role_runtime_contract_revision=@contract_revision AND image.role_runtime_contract_sha256=@contract_sha256
    WHERE environment.organization_id=@organization_id::uuid AND environment.id=@environment_id::uuid
      AND version.id=@source_id::uuid
), existing AS (
    SELECT candidate.id
    FROM source JOIN control_plane.runtime_environment_versions candidate
      ON candidate.id=source.head_id AND candidate.environment_set_id=source.environment_set_id
      AND candidate.organization_id=source.organization_id AND candidate.parent_version_id=source.id
      AND candidate.role_image_artifact_id=@image_id::uuid AND candidate.digest=@digest
      AND candidate.core_digest=@core_digest
    WHERE NOT EXISTS (SELECT 1 FROM control_plane.artifact_bindings file
        WHERE file.target_kind='ENVIRONMENT_KNOWLEDGE' AND file.environment_version_id IN (source.id,candidate.id))
), inserted AS (
    INSERT INTO control_plane.runtime_environment_versions
        (ref, organization_id, environment_set_id, version_number, parent_version_id,
         non_secret_values, secret_descriptors, role_image_artifact_id, selected_tools,
         core_digest, managed_workspace, resource_policy, volume_policy, network_policy, kubernetes_access_profile,
         resources_digest, volumes_digest, network_digest, rbac_digest, digest, created_by)
    SELECT @version_ref, source.organization_id, source.environment_set_id,
           (SELECT max(history.version_number)+1 FROM control_plane.runtime_environment_versions history
            WHERE history.environment_set_id=source.environment_set_id), source.id,
           source.non_secret_values, source.secret_descriptors, @image_id::uuid, source.selected_tools,
           @core_digest, source.managed_workspace, source.resource_policy, source.volume_policy, source.network_policy,
           source.kubernetes_access_profile, source.resources_digest, source.volumes_digest, source.network_digest,
           source.rbac_digest, @digest, @actor_id::uuid
    FROM source WHERE NOT EXISTS (SELECT 1 FROM existing)
    RETURNING id
), advanced AS (
    UPDATE control_plane.runtime_environment_sets environment
    SET current_version_id=CASE WHEN source.id=source.head_id THEN inserted.id ELSE source.head_id END,
        version=environment.version+1, updated_at=clock_timestamp()
    FROM source, inserted
    WHERE environment.id=source.environment_set_id AND environment.current_version_id=source.head_id
    RETURNING inserted.id,environment.version
), knowledge AS (
    UPDATE control_plane.artifact_bindings file SET environment_version_id=advanced.id
    FROM advanced
    WHERE file.target_kind='ENVIRONMENT_KNOWLEDGE' AND file.target_ref=@environment_ref
      AND file.environment_version_id=@source_id::uuid
)
SELECT id::text,version FROM advanced
UNION ALL SELECT id::text,0 FROM existing;
