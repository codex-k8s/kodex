-- name: automation_files__workflow :one
-- Только неизменяемая редакция успешно завершённого серверного процесса.
SELECT r.id::text, v.spec
FROM control_plane.runs r
JOIN control_plane.workflow_versions v ON v.id=r.workflow_version_id AND v.organization_id=r.organization_id
JOIN control_plane.workflows w ON w.id=v.workflow_id AND w.organization_id=r.organization_id AND w.project_id=r.project_id AND w.ref=r.target_ref
JOIN control_plane.catalog_access_targets target ON target.organization_id=r.organization_id AND target.kind='RUN'
  AND target.id=r.id AND target.project_id=r.project_id
WHERE r.organization_id=@organization_id::uuid AND r.project_id=@project_id::uuid AND r.ref=@run_ref
  AND r.target_type='WORKFLOW' AND r.id=r.root_run_id AND r.parent_run_id IS NULL
  AND r.state='SUCCEEDED' AND r.finished_at IS NOT NULL AND r.workflow_exception IS NULL
  AND v.spec->>'ExecutionMode'='SERVER_DAG_V1'
  AND control_plane.catalog_resource_visible(r.organization_id,@actor_id::uuid,'run.view','RUN',
      target.id,target.project_id,target.owner_id,target.related_ids,statement_timestamp(),false);
