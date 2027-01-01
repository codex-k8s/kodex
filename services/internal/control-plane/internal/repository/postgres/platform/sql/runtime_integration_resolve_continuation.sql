-- name: runtime_integration_resolve_continuation :one
SELECT node.id::text,
       node.run_id::text,
       node.root_run_id::text,
       node.agent_id::text,
       node.attempt,
       node.display_name,
       node.role,
       run.session_id::text,
       agent.ref,
       COALESCE(root.workflow_version_id::text,''),
       invocation.ref,
       invocation.state,
       COALESCE(invocation.result_summary,''),
       COALESCE(invocation.safe_error_code,''),
       gate.ref,
       gate.version,
       COALESCE(gate.decision,''),
       gate.decision_comment,
       CASE WHEN invocation.state='SUCCEEDED' THEN COALESCE(receipt.ref,'') ELSE '' END,
       root.workflow_version_id IS NULL AND agent.system_key IS NULL AND run.project_id IS NOT NULL
FROM control_plane.integration_invocations invocation
JOIN control_plane.run_nodes node ON node.id=invocation.node_id
JOIN control_plane.runs run ON run.id=node.run_id
JOIN control_plane.runs root ON root.id=node.root_run_id
JOIN control_plane.agents agent ON agent.id=node.agent_id
JOIN control_plane.owner_gates gate ON gate.integration_invocation_id=invocation.id
 AND ((@decision_gate_ref='' AND gate.kubernetes_child_id IS NULL)
   OR (@decision_gate_ref<>'' AND gate.ref=@decision_gate_ref AND gate.kubernetes_child_id IS NOT NULL
       AND EXISTS(SELECT 1 FROM control_plane.kubernetes_execution_children child
         JOIN control_plane.kubernetes_execution_plans plan ON plan.id=child.plan_id AND plan.organization_id=child.organization_id
         WHERE child.id=gate.kubernetes_child_id AND child.organization_id=invocation.organization_id
           AND plan.invocation_id=invocation.id)
       AND (gate.state IN('REJECTED','CANCELLED') OR (gate.state='APPROVED' AND invocation.state IN ('SUCCEEDED','FAILED','CANCELLED')))))
LEFT JOIN control_plane.integration_effect_receipts receipt ON receipt.id=invocation.effect_receipt_id
  AND receipt.invocation_id=invocation.id AND receipt.organization_id=invocation.organization_id
  AND receipt.effect_key=invocation.effect_key AND receipt.input_digest=invocation.input_digest
WHERE invocation.id=@invocation_id::uuid
  AND invocation.organization_id=@organization_id::uuid
  AND invocation.run_id=run.id
  AND node.organization_id=invocation.organization_id
  AND run.organization_id=invocation.organization_id
  AND root.organization_id=invocation.organization_id
  AND gate.organization_id=invocation.organization_id
  AND gate.project_id IS NOT DISTINCT FROM run.project_id
  AND (gate.scope_kind='PROJECT' OR (gate.scope_kind='ORGANIZATION'
       AND control_plane.owned_organization_assistant_run(gate.organization_id,root.id)))
  AND gate.root_run_id=root.id
  AND node.owner_rework_gate_id IS NULL
  AND NOT EXISTS(SELECT 1 FROM control_plane.workflow_versions version WHERE version.id=root.workflow_version_id
      AND version.organization_id=root.organization_id
      AND control_plane.workflow_evidence_delivery_operation(version.spec->>'ResultEvidenceProfile',invocation.operation))
  AND node.state='SUCCEEDED'
  AND node.finished_at IS NOT NULL
  AND (invocation.updated_at>node.finished_at OR invocation.operation='github.repository.bundle.publish'
    OR (invocation.operation IN ('github.git.push','github.git.propose','gitlab.git.push','gitlab.git.propose')
      AND invocation.approval_policy='HUMAN_EACH_EFFECT' AND gate.scope_kind='PROJECT'
      AND root.target_type='WORKFLOW' AND node.workflow_business_attempt BETWEEN 1 AND 4
      AND run.workflow_version_id=root.workflow_version_id AND EXISTS (
        SELECT 1 FROM control_plane.workflow_versions version
        WHERE version.id=root.workflow_version_id AND version.organization_id=root.organization_id
          AND version.spec->>'ExecutionMode'='SERVER_DAG_V1'))
    OR (@ordinary_gate_join AND root.id=run.id AND root.workflow_version_id IS NULL
      AND run.target_type='AGENT' AND agent.system_key IS NULL AND gate.kubernetes_child_id IS NULL))
  AND root.state IN ('RUNNING','WAITING_HUMAN')
  AND (invocation.operation<>'github.repository.bundle.publish' OR (
    agent.enabled AND agent.state='READY'
    AND EXISTS (SELECT 1 FROM control_plane.projects project WHERE project.id=run.project_id AND project.lifecycle='ACTIVE')
    AND EXISTS (SELECT 1 FROM control_plane.subjects initiator
      JOIN control_plane.catalog_access_targets target ON target.organization_id=initiator.organization_id AND target.kind='AGENT' AND target.id=agent.id
      WHERE initiator.id=root.initiated_by AND initiator.organization_id=invocation.organization_id AND initiator.active
        AND control_plane.catalog_resource_visible(invocation.organization_id,initiator.id,'agent.launch','AGENT',target.id,target.project_id,target.owner_id,target.related_ids,statement_timestamp(),false))
  ))
  AND ((gate.state='APPROVED' AND invocation.state IN ('SUCCEEDED','FAILED','CANCELLED'))
    OR (gate.state='REJECTED' AND invocation.state='REJECTED')
    OR (gate.state='CANCELLED' AND invocation.state='CANCELLED'))
  AND NOT EXISTS (
    SELECT 1 FROM control_plane.run_edges continuation
    WHERE continuation.root_run_id=root.id
      AND continuation.source_node_id=node.id
      AND continuation.type='CONTINUES'
  )
FOR UPDATE OF node,root
