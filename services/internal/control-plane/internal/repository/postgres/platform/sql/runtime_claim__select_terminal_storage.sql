-- name: runtime_claim__select_terminal_storage :many
SELECT node.id::text, node.ref, run.id::text, run.ref, run.root_run_id::text,
       COALESCE(run.project_id::text, ''), COALESCE(project.ref, ''),
       session.id::text, session.ref,
       CASE WHEN run.target_type = 'SYSTEM_ASSISTANT' AND agent.system_key = 'system-assistant'
                 AND agent.project_id IS NULL THEN 'system-assistant' ELSE '' END,
       storage.state = 'INITIALIZING'
FROM control_plane.run_nodes node
JOIN control_plane.runs run ON run.id = node.run_id AND run.organization_id = node.organization_id
JOIN control_plane.runs root ON root.id = run.root_run_id AND root.organization_id = run.organization_id
JOIN control_plane.sessions session ON session.id = run.session_id AND session.organization_id = run.organization_id
JOIN control_plane.session_storage storage ON storage.session_id = session.id AND storage.organization_id = run.organization_id
JOIN control_plane.agents agent ON agent.id = node.agent_id AND agent.organization_id = run.organization_id
LEFT JOIN control_plane.projects project ON project.id = run.project_id AND project.organization_id = run.organization_id
WHERE node.organization_id = @organization_id::uuid
  AND node.type = 'AGENT_EXECUTION' AND node.state = 'QUEUED'
  AND run.state IN ('QUEUED', 'RUNNING') AND root.state IN ('QUEUED', 'RUNNING')
  AND (storage.state IN ('ERROR', 'PURGED') OR (
      storage.state='INITIALIZING' AND storage.native_checkpoint IS NULL
      AND storage.native_session_id IS NULL AND storage.content_generation=0
      AND storage.provider_account_id=session.provider_account_id
      AND storage.runtime_revision_id=storage.native_writer_revision_id
      AND EXISTS (
          SELECT 1
          FROM control_plane.runtime_leases lease
          JOIN control_plane.runtime_revisions revision ON revision.id=lease.runtime_revision_id
            AND revision.organization_id=lease.organization_id AND revision.session_id=session.id
            AND revision.node_id=node.id AND revision.run_id=run.id AND revision.root_run_id=root.id
            AND revision.project_id=run.project_id AND revision.agent_id=node.agent_id
            AND revision.turn_id=node.turn_id AND revision.provider_account_id=COALESCE((
     SELECT binding.provider_account_id FROM control_plane.session_turns turn
     JOIN LATERAL control_plane.session_model_binding(turn.organization_id,turn.session_id,turn.turn_number) binding ON true
     WHERE turn.id=revision.turn_id AND turn.session_id=revision.session_id
       AND turn.organization_id=revision.organization_id AND turn.run_id=revision.run_id
   ),storage.provider_account_id)
            AND revision.generation=lease.generation AND revision.input_digest=lease.input_digest
          JOIN control_plane.session_workspace_storage workspace ON workspace.writer_lease_id=lease.id
            AND workspace.organization_id=session.organization_id AND workspace.session_id=session.id
            AND workspace.agent_id=revision.agent_id AND workspace.project_id=revision.project_id
          WHERE lease.organization_id=session.organization_id AND lease.ref=storage.native_writer_lease_ref
            AND lease.runtime_revision_id=storage.native_writer_revision_id AND lease.state='EXPIRED'
            AND lease.node_id=node.id AND lease.run_id=run.id AND revision.safe_snapshot->>'runtimeProvider'='opencode'
            AND revision.attempt=node.attempt AND revision.safe_snapshot #>> '{workspaceStorage,profile}'='SESSION_WORKSPACE_V2'
            AND revision.safe_snapshot #>> '{workspaceStorage,workspace_ref}'=workspace.ref
            AND revision.safe_snapshot #> '{workspaceStorage,generation}'=to_jsonb(workspace.generation)
            AND workspace.writer_released AND workspace.quiescence_record IS NOT NULL
            AND workspace.state IN ('CHECKPOINT_PENDING','CHECKPOINT_READY','DELETE_READY','ARCHIVED')
            AND NOT COALESCE((workspace.quiescence_record::jsonb->>'stopped_before_main')::boolean,false)
      )
  ))
ORDER BY node.created_at, node.id
FOR UPDATE OF node, storage SKIP LOCKED
LIMIT @limit;
