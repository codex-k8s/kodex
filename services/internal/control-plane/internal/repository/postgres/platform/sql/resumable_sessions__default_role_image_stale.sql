-- name: resumable_sessions__default_role_image_stale :one
-- Подтверждает отказ по конкретной закреплённой версии, не заменяя текущий допуск.
SELECT COALESCE(bool_or(artifact.signature_identity = 'platform-owned-bootstrap'), false),
       COALESCE(bool_or(artifact.signature_identity <> 'platform-owned-bootstrap'), false)
    FROM control_plane.agents agent
    JOIN control_plane.agent_runtime_environment_bindings binding ON binding.agent_id = agent.id
    JOIN control_plane.runtime_environment_versions version ON version.id = binding.environment_version_id
    JOIN control_plane.image_artifacts artifact ON artifact.id = version.role_image_artifact_id
    WHERE agent.organization_id = @organization_id::uuid
      AND agent.project_id = @project_id::uuid
      AND agent.ref = ANY(@agent_refs::text[])
      AND artifact.organization_id = agent.organization_id
      AND ((artifact.signature_identity = 'platform-owned-bootstrap' AND artifact.manifest_digest <> @default_role_image_digest)
           OR artifact.role_runtime_contract_revision <> @role_runtime_contract_revision
           OR artifact.role_runtime_contract_sha256 <> @role_runtime_contract_sha256)
      -- Локализуем причину отказа, сверяя остальные требования к исходной
      -- привязке. Реальный допуск уже отклонён по контракту установки.
      AND control_plane.agent_runtime_contract_ready(
          agent.organization_id, agent.project_id, ARRAY[agent.ref],
          artifact.role_runtime_contract_revision, artifact.role_runtime_contract_sha256, artifact.manifest_digest);
