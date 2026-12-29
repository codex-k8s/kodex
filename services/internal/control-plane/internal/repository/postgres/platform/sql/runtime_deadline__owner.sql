-- name: runtime_deadline__owner :one
WITH instant AS MATERIALIZED (SELECT clock_timestamp() AS checked_at)
SELECT node.id::text,node.ref,run.id::text,run.ref,run.root_run_id::text,
       COALESCE(run.project_id::text,''),COALESCE(project.ref,'')
FROM control_plane.runs run
JOIN control_plane.runs root ON root.id=run.root_run_id AND root.organization_id=run.organization_id
JOIN LATERAL (SELECT id,ref FROM control_plane.run_nodes
    WHERE run_id=run.id AND organization_id=run.organization_id AND root_run_id=run.root_run_id
      AND type=CASE WHEN run.id=run.root_run_id AND run.target_type='WORKFLOW' AND EXISTS (
        SELECT 1 FROM control_plane.workflow_versions version
        JOIN control_plane.workflows workflow ON workflow.id=version.workflow_id AND workflow.organization_id=version.organization_id
        WHERE version.id=run.workflow_version_id AND version.organization_id=run.organization_id
          AND workflow.project_id=run.project_id AND workflow.ref=run.target_ref
          AND version.spec->>'ExecutionMode'='SERVER_DAG_V1'
      ) THEN 'ROOT_PROCESS' ELSE 'AGENT_EXECUTION' END
      AND (type<>'ROOT_PROCESS' OR (parent_node_id IS NULL AND materialization_state='MATERIALIZED'))
    ORDER BY created_at,id LIMIT 1) node ON true
LEFT JOIN control_plane.projects project ON project.id=run.project_id AND project.organization_id=run.organization_id
CROSS JOIN instant
CROSS JOIN LATERAL (
    SELECT control_plane.workflow_gate_pause(run.organization_id,run.root_run_id,run.id,
        run.execution_started_at,instant.checked_at) AS paused
    OFFSET 0
) duration
WHERE run.organization_id=@organization_id::uuid AND run.ref=@run_ref
  AND run.execution_deadline_at<=instant.checked_at
  AND run.execution_deadline_at+duration.paused<=instant.checked_at AND root.state IN ('QUEUED','RUNNING','WAITING_HUMAN','CANCELLING');
