-- name: runtime_web_read__authority :one
SELECT actor.id::text,actor.ref,run.ref,agent.ref,project.id::text,project.ref,lease.expires_at,
       version.managed_workspace,version.resource_policy,version.volume_policy,
       version.network_policy,version.kubernetes_access_profile,version.resources_digest,
       version.volumes_digest,version.network_digest,version.rbac_digest
FROM control_plane.runtime_leases lease
JOIN control_plane.runtime_revisions revision ON revision.id=lease.runtime_revision_id
 AND revision.organization_id=lease.organization_id AND revision.run_id=lease.run_id
 AND revision.node_id=lease.node_id AND revision.generation=lease.generation
 AND revision.input_digest=lease.input_digest
JOIN control_plane.runs run ON run.id=lease.run_id AND run.organization_id=lease.organization_id
 AND run.session_id=revision.session_id AND run.root_run_id=revision.root_run_id
 AND run.project_id=revision.project_id AND run.state IN ('RUNNING','WAITING_HUMAN')
JOIN control_plane.runs root ON root.id=revision.root_run_id AND root.organization_id=lease.organization_id
 AND root.root_run_id=root.id AND root.project_id=run.project_id AND root.initiated_by=run.initiated_by
 AND root.state IN ('RUNNING','WAITING_HUMAN')
JOIN control_plane.run_nodes node ON node.id=revision.node_id AND node.organization_id=lease.organization_id
 AND node.run_id=run.id AND node.root_run_id=root.id AND node.agent_id=revision.agent_id
 AND node.turn_id=revision.turn_id AND node.attempt=revision.attempt
 AND node.type='AGENT_EXECUTION' AND node.state='RUNNING'
JOIN control_plane.session_turns turn ON turn.id=revision.turn_id AND turn.organization_id=lease.organization_id
 AND turn.run_id=run.id AND turn.session_id=revision.session_id AND turn.state='RUNNING'
JOIN control_plane.sessions session ON session.id=revision.session_id AND session.organization_id=lease.organization_id
 AND session.project_id=revision.project_id AND session.state='ACTIVE'
JOIN control_plane.session_storage storage ON storage.organization_id=lease.organization_id
 AND storage.session_id=session.id AND storage.project_id=revision.project_id
 AND storage.native_writer_lease_ref=lease.ref AND storage.native_writer_revision_id=revision.id
 AND storage.state IN ('INITIALIZING','LIVE')
JOIN control_plane.projects project ON project.id=revision.project_id AND project.organization_id=lease.organization_id
 AND project.lifecycle='ACTIVE'
JOIN control_plane.subjects actor ON actor.id=root.initiated_by AND actor.organization_id=lease.organization_id
 AND actor.active AND actor.kind='USER'
JOIN control_plane.agents agent ON agent.id=revision.agent_id AND agent.organization_id=lease.organization_id
 AND agent.project_id=project.id AND agent.system_key IS NULL AND agent.enabled AND agent.state IN ('READY','RUNNING')
JOIN control_plane.agent_runtime_environment_bindings binding ON binding.id=revision.environment_binding_id
 AND binding.organization_id=lease.organization_id AND binding.agent_id=agent.id
 AND binding.ref=revision.environment_binding_ref AND binding.version=revision.environment_binding_version
 AND binding.digest=revision.environment_binding_digest AND binding.environment_version_id=revision.runtime_environment_version_id
JOIN control_plane.runtime_environment_sets environment ON environment.id=binding.environment_set_id
 AND environment.organization_id=lease.organization_id AND environment.project_id=project.id
 AND environment.scope_kind='PROJECT' AND environment.state='ACTIVE' AND environment.ref=revision.runtime_environment_ref
JOIN control_plane.runtime_environment_versions version ON version.id=binding.environment_version_id
 AND version.organization_id=lease.organization_id AND version.environment_set_id=environment.id
 AND version.version_number=revision.runtime_environment_version AND version.digest=revision.runtime_environment_digest
 AND version.network_digest=revision.runtime_network_digest
WHERE lease.organization_id=@organization_id::uuid AND lease.ref=@lease_ref
  AND lease.fence_digest=@fence_digest AND lease.generation=@generation
  AND lease.state='CLAIMED' AND lease.expires_at>clock_timestamp()
  AND control_plane.runtime_execution_before_deadline(lease.organization_id,lease.run_id)
  AND revision.revision_digest=@revision_digest AND revision.safe_snapshot->>'revisionDigest'=revision.revision_digest
  AND revision.safe_snapshot->>'assistantScope'='NONE' AND revision.safe_snapshot->>'agentRef'=agent.ref
  AND revision.safe_snapshot->>'runtimeProvider'='opencode'
  AND revision.safe_snapshot#>'{environmentPolicy,network}'=version.network_policy
FOR SHARE OF lease NOWAIT;
