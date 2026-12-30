-- name: coordinator_retry__decision :one
SELECT root.id::text, root.project_id::text, project.ref, session.id::text, root.initiated_by::text,
       node.id::text, node.agent_id::text, agent.ref, node.attempt, node.display_name, node.role,
       turn.content, turn.turn_number, node.input_summary, node.version,
       COALESCE(failure.failure_phase,''), COALESCE(failure.effect_state,''), COALESCE(failure.retry_disposition,''),
       (SELECT count(*) FROM control_plane.run_edges retry
          JOIN control_plane.coordinator_failures origin ON origin.node_id=retry.source_node_id
          WHERE retry.root_run_id=root.id AND retry.type='RETRY_OF'),
       root.state=CASE WHEN @capture::boolean THEN 'RUNNING' ELSE 'FAILED' END
         AND (@capture::boolean OR root.safe_error_code=node.safe_error_code)
         AND session.next_turn_number=turn.turn_number+1
         AND session.state='ACTIVE' AND project.lifecycle='ACTIVE' AND agent.enabled AND agent.state='READY'
         AND EXISTS (SELECT 1 FROM control_plane.subjects actor WHERE actor.id=root.initiated_by
                     AND actor.organization_id=root.organization_id AND actor.active)
         AND NOT EXISTS (SELECT 1 FROM control_plane.run_edges outgoing WHERE outgoing.source_node_id=node.id)
         AND NOT EXISTS (SELECT 1 FROM control_plane.run_nodes cancelled WHERE cancelled.root_run_id=root.id
                         AND cancelled.state='CANCELLED')
         AND NOT EXISTS (SELECT 1 FROM control_plane.integration_invocations effect
                         JOIN control_plane.runs source ON source.id=effect.run_id
                         WHERE source.root_run_id=root.id AND (effect.node_id=node.id OR
                           effect.state IN ('WAITING_APPROVAL','READY','RUNNING','UNKNOWN_OUTCOME'))),
       lease.generation=1
         AND NOT EXISTS (SELECT 1 FROM control_plane.integration_invocations effect WHERE effect.node_id=node.id)
         AND NOT EXISTS (SELECT 1 FROM control_plane.repository_bundle_publications publication WHERE publication.origin_node_id=node.id)
         AND NOT EXISTS (SELECT 1 FROM control_plane.run_edges outgoing WHERE outgoing.source_node_id=node.id)
         AND NOT EXISTS (SELECT 1 FROM control_plane.runtime_leases other WHERE other.node_id=node.id AND other.id<>lease.id)
         AND NOT EXISTS (SELECT 1 FROM control_plane.model_input_snapshot_parts part WHERE part.organization_id=root.organization_id
                         AND part.runtime_revision_id=revision.id)
         AND NOT EXISTS (SELECT 1 FROM control_plane.run_events event WHERE event.root_run_id=root.id
                         AND event.node_ref=node.ref AND event.type IN ('TOOL_CALL_RECORDED','ARTIFACT_AVAILABLE'))
         AND EXISTS (SELECT 1 FROM control_plane.session_storage storage WHERE storage.session_id=session.id
                         AND storage.native_writer_lease_ref=lease.ref AND storage.native_writer_revision_id=revision.id
                         AND storage.state='LIVE' AND storage.native_checkpoint IS NOT NULL AND storage.content_generation>0)
         AND NOT EXISTS (SELECT 1 FROM control_plane.session_workspace_storage ws WHERE ws.session_id=session.id
                         AND (ws.state<>'WRITER_PENDING' OR ws.writer_lease_id IS DISTINCT FROM lease.id
                              OR ws.writer_acknowledgement IS NOT NULL OR ws.quiescence_record IS NOT NULL))
FROM control_plane.runs root
JOIN control_plane.projects project ON project.id=root.project_id AND project.organization_id=root.organization_id
JOIN control_plane.sessions session ON session.id=root.session_id AND session.organization_id=root.organization_id
  AND session.project_id=project.id AND session.target_type=root.target_type AND session.target_ref=root.target_ref
JOIN control_plane.workflow_versions version ON version.id=root.workflow_version_id AND version.organization_id=root.organization_id
JOIN control_plane.run_nodes node ON node.run_id=root.id AND node.root_run_id=root.id AND node.organization_id=root.organization_id
JOIN control_plane.agents agent ON agent.id=node.agent_id AND agent.organization_id=root.organization_id
JOIN control_plane.session_turns turn ON turn.id=node.turn_id AND turn.organization_id=root.organization_id
  AND turn.session_id=session.id AND turn.run_id=root.id AND turn.actor_kind='AGENT' AND turn.actor_ref=agent.ref AND turn.state='FAILED'
LEFT JOIN control_plane.coordinator_failures failure ON failure.node_id=node.id
JOIN control_plane.runtime_leases lease ON lease.node_id=node.id AND lease.organization_id=node.organization_id
  AND lease.run_id=root.id AND lease.state='COMPLETED'
  AND lease.id=CASE WHEN @capture::boolean THEN NULLIF(@lease_id,'')::uuid ELSE failure.lease_id END
JOIN control_plane.runtime_revisions revision ON revision.id=lease.runtime_revision_id AND revision.organization_id=node.organization_id
  AND revision.root_run_id=root.id AND revision.run_id=root.id AND revision.node_id=node.id
  AND revision.session_id=session.id AND revision.turn_id=turn.id AND revision.provider_account_id=session.provider_account_id
  AND revision.agent_id=agent.id AND revision.attempt=node.attempt AND revision.generation=lease.generation
WHERE root.organization_id=@organization_id::uuid AND root.ref=@run_ref AND node.ref=@node_ref
  AND root.root_run_id=root.id AND root.target_type='WORKFLOW' AND root.source='CONTROL_CENTER'
  AND (@capture::boolean OR root.initiated_by=NULLIF(@actor_id,'')::uuid)
  AND COALESCE(version.spec->>'ExecutionMode','') IN ('','MANAGER_DRIVEN')
  AND version.spec->>'CoordinatorAgentRef'=agent.ref
  AND node.type='AGENT_EXECUTION' AND node.state='FAILED' AND node.workflow_business_attempt=0
  AND node.workflow_step_key='workflow.coordinator.continue.'||node.attempt::text
  AND NOT node.human_gate_after AND node.owner_rework_gate_id IS NULL
  AND EXISTS (SELECT 1 FROM control_plane.run_edges previous WHERE previous.root_run_id=root.id
              AND previous.source_node_id=node.parent_node_id AND previous.target_node_id=node.id
              AND previous.type IN ('CONTINUES','RETRY_OF'));
