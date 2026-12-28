-- name: runtime_delegate__authority :one
-- Повтор использует новую аренду. Изменение прав, мандата, среды или цели
-- требует нового явного поручения вместо расширения полномочий повтора.
-- Возврат этапа после решения человека тоже создаёт RETRY_OF. Ему не нужна
-- квитанция об ошибке независимого поручения. Допуск этапа проверяет процесс.
SELECT child.retry_of_run_id IS NULL OR (
    root.target_type='WORKFLOW' AND root.workflow_version_id IS NOT NULL
    AND child.workflow_version_id=root.workflow_version_id
) OR EXISTS (
    SELECT 1 FROM control_plane.runtime_revisions previous
    JOIN control_plane.runs original ON original.id=previous.run_id
      AND original.organization_id=previous.organization_id AND original.state='FAILED'
    JOIN control_plane.run_nodes node ON node.id=previous.node_id AND node.run_id=original.id
      AND node.attempt=previous.attempt AND node.turn_id=previous.turn_id AND node.state='FAILED'
    JOIN control_plane.callback_receipts receipt ON receipt.child_run_id=original.id
      AND receipt.result_snapshot->>'nodeRef'=node.ref
      AND receipt.result_snapshot->>'resultSummary'='i18n:CHILD_AGENT_FAILED_RETRYABLE'
    WHERE previous.run_id=child.retry_of_run_id AND previous.organization_id=fresh.organization_id
      AND previous.root_run_id=fresh.root_run_id AND previous.project_id=fresh.project_id
      AND previous.agent_id=fresh.agent_id AND previous.provider_account_id=fresh.provider_account_id
      AND previous.capabilities=fresh.capabilities
      AND previous.integration_grants_digest=fresh.integration_grants_digest
      AND previous.runtime_environment_version_id IS NOT DISTINCT FROM fresh.runtime_environment_version_id
      AND previous.runtime_network_digest=fresh.runtime_network_digest
      AND previous.runtime_rbac_profile_digest=fresh.runtime_rbac_profile_digest
      -- Имя ServiceAccount привязано к отдельной аренде, профили и правила должны совпадать.
      AND previous.safe_snapshot #> '{effectiveKubernetesAccess,profile}' = fresh.safe_snapshot #> '{effectiveKubernetesAccess,profile}'
      AND previous.safe_snapshot #> '{effectiveKubernetesAccess,rules}' = fresh.safe_snapshot #> '{effectiveKubernetesAccess,rules}'
      AND previous.role_image_artifact_id IS NOT DISTINCT FROM fresh.role_image_artifact_id
)
FROM control_plane.runtime_revisions fresh
JOIN control_plane.runs child ON child.id=fresh.run_id AND child.organization_id=fresh.organization_id
JOIN control_plane.runs root ON root.id=fresh.root_run_id AND root.root_run_id=root.id
    AND root.organization_id=fresh.organization_id AND root.project_id=fresh.project_id
    AND root.id=child.root_run_id
WHERE fresh.id=$1::uuid AND fresh.organization_id=$2::uuid
