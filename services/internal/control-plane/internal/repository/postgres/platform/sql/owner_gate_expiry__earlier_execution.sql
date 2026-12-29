-- name: owner_gate_expiry__earlier_execution :one
SELECT node.id::text,node.ref,run.id::text,run.ref,run.root_run_id::text,
       COALESCE(run.project_id::text,''),COALESCE(project.ref,''),run.execution_deadline_at+duration.paused
FROM control_plane.runs run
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
CROSS JOIN LATERAL (
    SELECT control_plane.workflow_gate_pause(run.organization_id,run.root_run_id,run.id,
        run.execution_started_at,@expires_at::timestamptz) AS paused
    OFFSET 0
) duration
WHERE run.organization_id=@organization_id::uuid AND run.root_run_id=@root_run_id::uuid
  AND run.execution_deadline_at<=@expires_at::timestamptz
  AND run.execution_deadline_at+duration.paused<=@expires_at::timestamptz
  AND (run.state IN ('QUEUED','RUNNING','WAITING_HUMAN','CANCELLING') OR EXISTS (
    SELECT 1 FROM control_plane.owner_gates gate
    JOIN control_plane.run_nodes gate_node ON gate_node.id=gate.node_id AND gate_node.organization_id=gate.organization_id
    WHERE gate.organization_id=run.organization_id AND gate_node.run_id=run.id AND gate.state='OPEN'
  ) OR (run.state IN ('FAILED','SUCCEEDED') AND EXISTS (
    -- После остановки модели одобренная запись остаётся частью бюджета этапа.
    -- Учитываем её до результата или перехода к отдельной сверке.
    SELECT 1 FROM control_plane.integration_invocations action
    JOIN control_plane.workflow_versions version ON version.id=run.workflow_version_id
      AND version.organization_id=run.organization_id AND version.spec->>'ExecutionMode'='SERVER_DAG_V1'
    WHERE action.organization_id=run.organization_id AND action.run_id=run.id
      AND action.risk<>'READ' AND action.state IN ('READY','RUNNING') AND action.effect_receipt_id IS NULL
  )))
ORDER BY run.execution_deadline_at+duration.paused,run.id LIMIT 1;
