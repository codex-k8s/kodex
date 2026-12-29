-- name: runtime_gate__resumed_outcomes :many
-- Историю получает лишь тот же ход и попытка. Вытеснение может повториться
-- после выдачи уведомления, поэтому ищем аренду, при которой открыто решение.
SELECT i.ref,i.operation,i.state,i.safe_error_code,COALESCE(receipt.ref,''),
       gate.ref,gate.version,gate.decision,gate.decision_comment
FROM control_plane.run_nodes node
JOIN control_plane.runs run ON run.id=node.run_id AND run.organization_id=node.organization_id
    AND run.root_run_id=node.root_run_id AND run.target_type='AGENT'
JOIN control_plane.integration_invocations i ON i.node_id=node.id AND i.run_id=run.id
    AND i.organization_id=node.organization_id AND i.risk<>'READ'
JOIN control_plane.owner_gates gate ON gate.integration_invocation_id=i.id AND gate.organization_id=i.organization_id
    AND gate.root_run_id=run.root_run_id AND gate.project_id=run.project_id AND gate.scope_kind='PROJECT'
    AND gate.kubernetes_child_id IS NULL
JOIN control_plane.run_nodes decision ON decision.id=gate.node_id AND decision.organization_id=node.organization_id
    AND decision.root_run_id=node.root_run_id AND decision.run_id=run.id AND decision.parent_node_id=node.id AND decision.type='HUMAN_GATE'
LEFT JOIN control_plane.integration_effect_receipts receipt ON receipt.id=i.effect_receipt_id
    AND receipt.organization_id=i.organization_id AND receipt.invocation_id=i.id AND receipt.effect_key=i.effect_key
    AND receipt.input_digest=i.input_digest AND receipt.result_summary=i.result_summary
WHERE node.organization_id=@organization_id::uuid AND node.id=@node_id::uuid AND node.run_id=@run_id::uuid
    AND node.root_run_id=@root_id::uuid AND node.turn_id=@turn_id::uuid AND node.attempt=@attempt
    AND node.state='QUEUED' AND node.type='AGENT_EXECUTION' AND node.finished_at IS NULL
    AND run.session_id=@session_id::uuid AND run.project_id=@project_id::uuid
    AND ((run.id=run.root_run_id AND run.workflow_version_id IS NULL) OR EXISTS (
        SELECT 1 FROM control_plane.runs root JOIN control_plane.workflow_versions version
            ON version.id=root.workflow_version_id AND version.organization_id=root.organization_id
        WHERE root.id=run.root_run_id AND root.organization_id=run.organization_id AND root.project_id=run.project_id
            AND root.target_type='WORKFLOW' AND version.id=run.workflow_version_id
            AND version.spec->>'ExecutionMode'='SERVER_DAG_V1' AND node.workflow_business_attempt>0))
    AND ((gate.state='APPROVED' AND gate.decision='APPROVE' AND i.state IN ('SUCCEEDED','FAILED','CANCELLED'))
      OR (gate.state='REJECTED' AND gate.decision='REJECT' AND i.state='REJECTED')
      OR (gate.state='CANCELLED' AND gate.decision='CANCEL' AND i.state='CANCELLED'))
    AND EXISTS (
        SELECT 1 FROM control_plane.runtime_revisions revision
        JOIN control_plane.runtime_leases lease ON lease.runtime_revision_id=revision.id
            AND lease.organization_id=revision.organization_id AND lease.run_id=revision.run_id AND lease.node_id=revision.node_id
            AND lease.generation=revision.generation AND lease.input_digest=revision.input_digest
        WHERE revision.organization_id=node.organization_id AND revision.project_id=run.project_id
            AND revision.run_id=run.id AND revision.root_run_id=node.root_run_id AND revision.node_id=node.id
            AND revision.agent_id=node.agent_id AND revision.turn_id=node.turn_id
            AND revision.session_id=run.session_id AND revision.attempt=node.attempt
            AND lease.state='EXPIRED' AND lease.writer_admission IS DISTINCT FROM 'PENDING'
            AND lease.created_at<=i.created_at AND lease.created_at<=gate.created_at
            AND NOT EXISTS (SELECT 1 FROM control_plane.runtime_leases later
                WHERE later.organization_id=node.organization_id AND later.node_id=node.id
                    AND later.generation>lease.generation AND later.created_at<=i.created_at)
    )
ORDER BY gate.created_at,gate.ref;
