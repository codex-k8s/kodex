-- name: work_message_mark_pump :exec
UPDATE control_plane.runs run SET work_message_pump=TRUE
WHERE run.organization_id=@organization_id::uuid AND run.ref=@run_ref AND run.session_id=@session_id::uuid
  AND run.id=run.root_run_id AND run.state IN ('RUNNING','QUEUED') AND NOT run.work_message_pump
  AND (run.target_type='AGENT' OR (run.target_type='WORKFLOW' AND EXISTS (
      SELECT 1 FROM control_plane.workflow_versions version
      WHERE version.id=run.workflow_version_id AND version.organization_id=run.organization_id
        AND COALESCE(version.spec->>'ExecutionMode','') IN ('','MANAGER_DRIVEN')
  ) AND (SELECT count(*) FROM control_plane.run_nodes node WHERE node.root_run_id=run.id AND node.organization_id=run.organization_id)=2
  AND EXISTS (
      SELECT 1 FROM control_plane.run_nodes node WHERE node.root_run_id=run.id AND node.run_id=run.id
        AND node.organization_id=run.organization_id AND node.type='AGENT_EXECUTION' AND node.workflow_step_key=''
  )));
