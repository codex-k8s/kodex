-- name: workflow_git__join :one
-- Только решение для действия физического хода, завершившегося позже действия.
-- Не подхватываем квитанции предыдущего хода или другой бизнес-попытки.
SELECT invocation.id::text
FROM control_plane.run_nodes node
JOIN control_plane.run_nodes anchor ON anchor.id=COALESCE(node.workflow_step_origin_node_id,node.id)
    AND anchor.organization_id=node.organization_id AND anchor.root_run_id=node.root_run_id
    AND anchor.workflow_step_key=node.workflow_step_key AND anchor.agent_id=node.agent_id
CROSS JOIN LATERAL jsonb_array_elements(anchor.workflow_effect_intents) intent(value)
JOIN control_plane.integration_invocations invocation ON invocation.organization_id=node.organization_id
    AND invocation.ref=intent.value->>'invocationRef' AND invocation.operation=intent.value->>'operation'
    AND invocation.effect_key=intent.value->>'effectKey' AND invocation.input_digest=intent.value->>'inputDigest'
JOIN control_plane.owner_gates gate ON gate.organization_id=invocation.organization_id
    AND gate.root_run_id=@root_run_id::uuid AND gate.integration_invocation_id=invocation.id
    AND gate.scope_kind='PROJECT' AND gate.state IN ('APPROVED','REJECTED','CANCELLED')
WHERE node.organization_id=@organization_id::uuid AND node.id=@node_id::uuid AND node.root_run_id=@root_run_id::uuid
    AND node.state='SUCCEEDED' AND node.owner_rework_gate_id IS NULL
    AND invocation.run_id=node.run_id AND invocation.node_id=node.id
    AND invocation.operation=ANY(@operations::text[]) AND invocation.approval_policy='HUMAN_EACH_EFFECT'
    AND invocation.state IN ('SUCCEEDED','FAILED','REJECTED','CANCELLED') AND invocation.updated_at<=node.finished_at
    AND intent.value->>'originNodeId'=node.id::text AND intent.value->>'originRunId'=node.run_id::text
    AND intent.value->>'originRevisionId'=@runtime_revision_id AND intent.value->>'originLeaseId'=@lease_id
    AND intent.value->>'originBusinessAttempt'=node.workflow_business_attempt::text
ORDER BY invocation.created_at DESC,invocation.id DESC LIMIT 1;
