-- name: runtime_completeexecution_select_agent_capability :one
SELECT $2::text=ANY(agent.capabilities)
       AND COALESCE(revision.safe_snapshot->'capabilities','[]'::jsonb) ? $2::text
       AND (COALESCE(revision.safe_snapshot#>>'{environmentPolicy,managed_workspace}','false')='false'
         OR EXISTS (
           SELECT 1
           FROM control_plane.agent_runtime_environment_bindings binding
           JOIN control_plane.runtime_environment_sets environment ON environment.id=binding.environment_set_id
            AND environment.organization_id=revision.organization_id AND environment.project_id=revision.project_id
            AND environment.scope_kind='PROJECT' AND environment.state='ACTIVE' AND environment.ref=revision.runtime_environment_ref
           JOIN control_plane.runtime_environment_versions version ON version.id=binding.environment_version_id
            AND version.organization_id=revision.organization_id AND version.environment_set_id=environment.id
            AND version.version_number=revision.runtime_environment_version AND version.digest=revision.runtime_environment_digest
            AND version.managed_workspace AND version.resources_digest=revision.runtime_resources_digest
            AND version.resource_policy=revision.safe_snapshot#>'{environmentPolicy,resources}'
           WHERE binding.id=revision.environment_binding_id AND binding.organization_id=revision.organization_id
             AND binding.agent_id=agent.id AND binding.ref=revision.environment_binding_ref
             AND binding.version=revision.environment_binding_version AND binding.digest=revision.environment_binding_digest
             AND binding.environment_version_id=revision.runtime_environment_version_id
             AND agent.enabled AND agent.state IN ('READY','RUNNING') AND agent.project_id=revision.project_id
           FOR SHARE OF binding, environment
         )),
       actor.ref,
       COALESCE(revision.safe_snapshot#>>'{environmentPolicy,managed_workspace}','false')='true'
FROM control_plane.run_nodes node
JOIN control_plane.agents agent
  ON agent.id=node.agent_id
 AND agent.organization_id=node.organization_id
JOIN control_plane.runtime_leases lease ON lease.node_id=node.id
 AND lease.organization_id=node.organization_id AND lease.id=$4::uuid
JOIN control_plane.runtime_revisions revision ON revision.id=lease.runtime_revision_id
 AND revision.organization_id=lease.organization_id
JOIN control_plane.runs run ON run.id=node.run_id
JOIN control_plane.runs root_run ON root_run.id=run.root_run_id
 AND root_run.organization_id=node.organization_id
JOIN control_plane.subjects actor ON actor.id=root_run.initiated_by
 AND actor.organization_id=node.organization_id AND actor.active
WHERE node.organization_id=$1::uuid
  AND node.id=$3::uuid
FOR SHARE OF agent, actor
