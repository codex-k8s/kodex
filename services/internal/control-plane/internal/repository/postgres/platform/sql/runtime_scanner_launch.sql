-- name: runtime_scanner_launch :one
SELECT a.capabilities, e.selected_tools, e.managed_workspace, e.resource_policy,
       e.volume_policy, e.network_policy, e.kubernetes_access_profile,
       e.resources_digest, e.volumes_digest, e.network_digest, e.rbac_digest
FROM control_plane.agents a
JOIN control_plane.agent_runtime_environment_bindings binding ON binding.agent_id = a.id
JOIN control_plane.runtime_environment_sets environment
  ON environment.id = binding.environment_set_id AND environment.state = 'ACTIVE'
JOIN control_plane.runtime_environment_versions e ON e.id =
     CASE WHEN a.project_id IS NULL AND a.system_key = 'system-assistant'
               AND binding.environment_version_id IS NULL
          THEN environment.current_version_id ELSE binding.environment_version_id END
WHERE a.organization_id = @organization_id::uuid AND a.ref = @agent_ref
  AND (a.project_id = NULLIF(@project_id, '')::uuid
       OR (a.project_id IS NULL AND a.system_key = 'system-assistant'))
