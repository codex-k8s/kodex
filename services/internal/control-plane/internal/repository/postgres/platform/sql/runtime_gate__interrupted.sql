-- name: runtime_gate__interrupted :one
-- Предыдущие решения, соседние узлы и остановка по команде пользователя не дают основания для возврата в очередь.
SELECT EXISTS (
    SELECT 1
    FROM control_plane.runtime_leases lease
    JOIN control_plane.run_nodes node ON node.id=lease.node_id AND node.organization_id=lease.organization_id
        AND node.run_id=lease.run_id AND node.type='AGENT_EXECUTION' AND node.state='RUNNING' AND node.finished_at IS NULL
    JOIN control_plane.runs run ON run.id=node.run_id AND run.organization_id=node.organization_id AND run.root_run_id=node.root_run_id
    JOIN control_plane.runs root ON root.id=node.root_run_id AND root.organization_id=node.organization_id AND root.project_id=run.project_id
    JOIN control_plane.runtime_revisions revision ON revision.id=lease.runtime_revision_id AND revision.organization_id=lease.organization_id
        AND revision.node_id=node.id AND revision.run_id=run.id AND revision.root_run_id=root.id AND revision.project_id=run.project_id
        AND revision.session_id=run.session_id AND revision.turn_id=node.turn_id AND revision.agent_id=node.agent_id
        AND revision.attempt=node.attempt AND revision.generation=lease.generation AND revision.input_digest=lease.input_digest
    JOIN control_plane.integration_invocations invocation ON invocation.node_id=node.id AND invocation.run_id=run.id
        AND invocation.organization_id=run.organization_id AND invocation.risk<>'READ'
    JOIN control_plane.owner_gates gate ON gate.integration_invocation_id=invocation.id AND gate.root_run_id=root.id
        AND gate.project_id=run.project_id AND gate.organization_id=run.organization_id AND gate.created_at>=lease.created_at
    JOIN control_plane.run_nodes decision ON decision.id=gate.node_id AND decision.organization_id=node.organization_id
        AND decision.root_run_id=root.id AND decision.run_id=run.id AND decision.parent_node_id=node.id AND decision.type='HUMAN_GATE'
    JOIN control_plane.run_edges edge ON edge.organization_id=run.organization_id AND edge.root_run_id=root.id
        AND edge.source_node_id=node.id AND edge.target_node_id=decision.id AND edge.type='WAITING_FOR'
    WHERE lease.organization_id=@organization_id::uuid AND lease.id=@lease_id::uuid AND lease.state='CLAIMED'
        AND node.id=@node_id::uuid AND root.id=@root_run_id::uuid AND run.target_type='AGENT'
        AND root.state IN ('RUNNING','WAITING_HUMAN') AND run.state IN ('RUNNING','WAITING_HUMAN')
        AND ((root.id=run.id AND root.workflow_version_id IS NULL) OR
            (root.id<>run.id AND root.target_type='WORKFLOW' AND root.workflow_version_id=run.workflow_version_id AND EXISTS (
                SELECT 1 FROM control_plane.workflow_versions version WHERE version.id=root.workflow_version_id
                AND version.organization_id=root.organization_id AND version.spec->>'ExecutionMode'='SERVER_DAG_V1')))
        AND ((gate.state='OPEN' AND invocation.state='WAITING_APPROVAL' AND invocation.generation=0)
          OR (gate.state='APPROVED' AND gate.decision='APPROVE' AND invocation.state IN ('READY','RUNNING','UNKNOWN_OUTCOME')))
        AND NOT EXISTS (
            SELECT 1 FROM control_plane.work_message_deliveries delivery
            JOIN control_plane.work_messages message ON message.id=delivery.message_id AND message.organization_id=root.organization_id
                AND message.root_run_id=root.id AND message.mode='STOP'
            WHERE delivery.claim_lease_id=lease.id AND delivery.claim_generation=lease.generation AND delivery.state='STOPPED')
);
