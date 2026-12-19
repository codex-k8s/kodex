-- name: queries_listruns_select_runs_organization_id_ref_project_id :many
SELECT s.id::text, r.work_message_pump,
       r.ref,COALESCE(p.ref,''),s.ref,root.ref,COALESCE(parent.ref,''),COALESCE(retry.ref,''),r.title,r.title_source,COALESCE(r.presentation_metadata->>'activitySummary',''),CASE WHEN r.state IN ('QUEUED','RUNNING') THEN COALESCE(r.presentation_metadata->>'runtimeQueueReason','') ELSE '' END,
       CASE WHEN r.state IN ('QUEUED','RUNNING') THEN (
           SELECT CASE WHEN workspace.state='WRITING' THEN 'QUIESCING' ELSE workspace.state END
           FROM control_plane.session_workspace_storage workspace
           WHERE workspace.organization_id=r.organization_id AND workspace.session_id=r.session_id
             AND workspace.project_id=r.project_id
             AND (workspace.state IN ('QUIESCING','CHECKPOINT_PENDING','RESTORE_READY','RESTORING')
                  OR (workspace.state='WRITING' AND NOT workspace.writer_released AND EXISTS (
                      SELECT 1 FROM control_plane.runtime_leases writer
                      WHERE writer.organization_id=workspace.organization_id AND writer.id=workspace.writer_lease_id
                        AND writer.state IN ('COMPLETED','CANCELLED','EXPIRED'))))
             AND (workspace.state <> 'CHECKPOINT_PENDING' OR NOT control_plane.session_workspace_snapshot_failed(
                      workspace.organization_id, workspace.project_id, workspace.session_id))
             AND EXISTS (SELECT 1 FROM control_plane.run_nodes pending
                         WHERE pending.organization_id=r.organization_id AND pending.run_id=r.id
                           AND pending.agent_id=workspace.agent_id AND pending.type='AGENT_EXECUTION'
                           AND pending.state='QUEUED')
       ) END,
       CASE WHEN r.work_message_pump THEN '' ELSE r.task END,
       r.state,r.source,r.result_summary,r.safe_error_code,r.safe_error_message,sub.display_name,r.target_type,r.target_ref,COALESCE(a.name,w.name,sa.name,r.target_ref),COALESCE(a.version,w.version,sa.version,0),r.attempt,r.graph_revision,r.event_sequence,r.version,r.input,COALESCE(input_attachment_set.ref,''),
       COALESCE((SELECT array_agg(artifact.ref ORDER BY artifact.created_at) FROM control_plane.artifacts artifact JOIN control_plane.runs artifact_run ON artifact_run.id=artifact.run_id WHERE artifact_run.root_run_id=r.root_run_id),'{}'::text[]),
       COALESCE((SELECT array_agg(gate.ref ORDER BY gate.created_at) FROM control_plane.owner_gates gate WHERE gate.root_run_id=r.root_run_id),'{}'::text[]),
       r.usage,r.created_at,r.started_at,r.finished_at,
       (@role IN ('OWNER','ADMINISTRATOR') OR EXISTS(
         SELECT 1 FROM control_plane.memberships m
         WHERE m.project_id=r.project_id AND m.subject_id=@actor_id::uuid AND m.active AND 'CANCEL_RUNS'=ANY(m.permissions)
       )),
       (@role IN ('OWNER','ADMINISTRATOR') OR EXISTS(
         SELECT 1 FROM control_plane.memberships m
         WHERE m.project_id=r.project_id AND m.subject_id=@actor_id::uuid AND m.active AND 'LAUNCH_RUNS'=ANY(m.permissions)
       ))
FROM control_plane.runs r
LEFT JOIN control_plane.projects p ON p.id=r.project_id AND p.organization_id=r.organization_id
JOIN control_plane.sessions s ON s.id=r.session_id AND s.organization_id=r.organization_id
JOIN control_plane.runs root ON root.id=r.root_run_id AND root.organization_id=r.organization_id
LEFT JOIN control_plane.runs parent ON parent.id=r.parent_run_id
LEFT JOIN control_plane.runs retry ON retry.id=r.retry_of_run_id
JOIN control_plane.subjects sub ON sub.id=r.initiated_by
LEFT JOIN control_plane.agents a ON r.target_type IN ('AGENT','SYSTEM_ASSISTANT') AND a.ref=r.target_ref AND a.organization_id=r.organization_id
LEFT JOIN control_plane.workflows w ON r.target_type='WORKFLOW' AND w.ref=r.target_ref AND w.organization_id=r.organization_id
LEFT JOIN control_plane.agents sa ON r.target_type='SYSTEM_ASSISTANT' AND sa.system_key='system-assistant' AND sa.organization_id=r.organization_id
LEFT JOIN control_plane.attachment_sets input_attachment_set ON input_attachment_set.id=r.input_attachment_set_id
WHERE r.organization_id=@organization_id::uuid
  AND (r.project_id IS NULL OR p.lifecycle = 'ACTIVE')
  AND (@project_ref='' OR p.ref=@project_ref)
  AND (@query='' OR
       strpos(lower(r.title),lower(@query)) > 0 OR
       strpos(lower(r.task),lower(@query)) > 0 OR
       strpos(lower(COALESCE(r.presentation_metadata->>'activitySummary','')),lower(@query)) > 0 OR
       strpos(lower(r.result_summary),lower(@query)) > 0 OR
       strpos(lower(sub.display_name),lower(@query)) > 0 OR
       strpos(lower(COALESCE(a.name,w.name,sa.name,r.target_ref)),lower(@query)) > 0)
  AND (@cursor_at::timestamptz IS NULL OR (r.created_at, r.ref) < (@cursor_at::timestamptz, @cursor_ref::text))
  AND (cardinality(@states::text[]) = 0 OR r.state = ANY(@states::text[]))
  AND (@authority_project_id='' OR r.project_id = NULLIF(@authority_project_id,'')::uuid)
  AND EXISTS (SELECT 1 FROM control_plane.catalog_access_targets target
      WHERE target.organization_id=r.organization_id AND target.kind='RUN' AND target.id=r.id
        AND control_plane.catalog_resource_visible(r.organization_id, @actor_id::uuid, 'run.view', target.kind,
            target.id, target.project_id, target.owner_id, target.related_ids, transaction_timestamp()))
ORDER BY r.created_at DESC, r.ref DESC
LIMIT @limit
