-- name: work_message_workflow_coordinator :one
SELECT project.ref, workflow.ref, version.ref, coordinator.ref, coordinator.id::text, project.id::text,
       'platform.artifact.manage'=ANY(coordinator.capabilities)
FROM control_plane.runs predecessor
JOIN control_plane.sessions session ON session.id=predecessor.session_id AND session.organization_id=predecessor.organization_id
  AND session.project_id=predecessor.project_id AND session.target_type='WORKFLOW' AND session.target_ref=predecessor.target_ref
JOIN control_plane.projects project ON project.id=session.project_id AND project.organization_id=session.organization_id
JOIN control_plane.workflow_versions version ON version.id=predecessor.workflow_version_id AND version.organization_id=session.organization_id
JOIN control_plane.workflows workflow ON workflow.id=version.workflow_id AND workflow.organization_id=session.organization_id
  AND workflow.project_id=project.id AND workflow.ref=session.target_ref AND workflow.state='PUBLISHED'
  AND workflow.published_version=version.version_number
JOIN control_plane.agents coordinator ON coordinator.id=workflow.coordinator_agent_id AND coordinator.organization_id=session.organization_id
  AND coordinator.project_id=project.id AND coordinator.ref=version.spec->>'CoordinatorAgentRef'
  AND coordinator.enabled AND coordinator.state='READY'
JOIN control_plane.session_storage storage ON storage.session_id=session.id AND storage.organization_id=session.organization_id
  AND storage.state='LIVE' AND storage.native_checkpoint->>'version'=@native_version
  AND storage.native_writer_lease_ref IS NULL
JOIN control_plane.runtime_revisions revision ON revision.id=storage.runtime_revision_id
  AND revision.organization_id=session.organization_id AND revision.project_id=project.id
  AND revision.session_id=session.id AND revision.agent_id=coordinator.id AND revision.provider='opencode'
JOIN control_plane.runs checkpoint_run ON checkpoint_run.id=revision.run_id AND checkpoint_run.organization_id=session.organization_id
  AND checkpoint_run.id=checkpoint_run.root_run_id AND checkpoint_run.session_id=session.id AND checkpoint_run.target_type='WORKFLOW'
  AND checkpoint_run.target_ref=workflow.ref AND checkpoint_run.workflow_version_id=version.id
JOIN control_plane.run_nodes node ON node.id=revision.node_id AND node.organization_id=session.organization_id
  AND node.run_id=checkpoint_run.id AND node.type='AGENT_EXECUTION' AND node.agent_id=coordinator.id
  AND (node.workflow_step_key LIKE 'workflow.coordinator.%' OR checkpoint_run.work_message_pump AND node.workflow_step_key='')
WHERE predecessor.organization_id=@organization_id::uuid AND predecessor.ref=@run_ref
  AND predecessor.session_id=@session_id::uuid AND predecessor.id=predecessor.root_run_id AND predecessor.target_type='WORKFLOW'
  AND predecessor.state IN ('SUCCEEDED','FAILED','CANCELLED') AND project.lifecycle='ACTIVE' AND session.state='ACTIVE'
  AND checkpoint_run.initiated_by=@actor_id::uuid
  AND COALESCE(version.spec->>'ExecutionMode','') IN ('','MANAGER_DRIVEN');
