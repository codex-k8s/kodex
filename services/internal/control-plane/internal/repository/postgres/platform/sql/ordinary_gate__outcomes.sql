-- name: ordinary_gate__outcomes :many
-- Версии вызова, решения и результата читает владелец. Событие инструмента
-- подтверждает лишь выдачу конечного статуса в том же ходе. Ожидание согласования
-- и вызов другого инструмента не считаются получением результата.
SELECT i.id::text,i.ref,i.operation,i.state,COALESCE(i.result_summary,''),COALESCE(i.safe_error_code,''),
       COALESCE(receipt.ref,''),i.input_digest,gate.ref,gate.version,COALESCE(gate.decision,''),gate.decision_comment,
       gate.state,
       EXISTS (
         SELECT 1 FROM control_plane.run_events event
         WHERE event.organization_id=node.organization_id AND event.root_run_id=node.root_run_id
           AND event.node_ref=node.ref AND event.type='TOOL_CALL_RECORDED'
           AND event.safe_delta->'Execution'->>'NodeRef'=node.ref
           AND event.safe_delta->'Execution'->>'TurnRef'=turn.ref
           AND event.safe_delta->'Execution'->>'RunRef'=root.ref
           AND event.safe_delta->'Execution'->>'SessionRef'=session.ref
           AND event.safe_delta->'Execution'->>'Attempt'=node.attempt::text
           AND event.tool_call->>'tool'='invoke_integration' AND event.tool_call->>'state'='SUCCEEDED'
           AND event.tool_call->>'grantRef'=g.ref AND event.tool_call->>'capabilityRef'=i.capability_key
           AND CASE WHEN pg_input_is_valid(event.tool_call->>'safeResult','jsonb')
                 THEN (event.tool_call->>'safeResult')::jsonb END =
               jsonb_build_object('version',1,'state',i.state,'invocationRef',i.ref,'inputSHA256',i.input_digest)
       )
FROM control_plane.run_nodes node
JOIN control_plane.runs root ON root.id=node.run_id AND root.id=node.root_run_id AND root.root_run_id=root.id
 AND root.organization_id=node.organization_id AND root.workflow_version_id IS NULL AND root.target_type='AGENT'
 AND root.state IN ('RUNNING','WAITING_HUMAN')
JOIN control_plane.agents agent ON agent.id=node.agent_id AND agent.organization_id=root.organization_id
 AND agent.project_id=root.project_id AND agent.system_key IS NULL
JOIN control_plane.sessions session ON session.id=root.session_id AND session.organization_id=root.organization_id
 AND session.project_id=root.project_id
JOIN control_plane.session_turns turn ON turn.id=node.turn_id AND turn.session_id=session.id AND turn.run_id=root.id
JOIN control_plane.runtime_leases lease ON lease.organization_id=root.organization_id AND lease.node_id=node.id
 AND lease.run_id=root.id AND lease.state='COMPLETED'
JOIN control_plane.runtime_revisions revision ON revision.id=lease.runtime_revision_id
 AND revision.organization_id=lease.organization_id AND revision.project_id=root.project_id
 AND revision.run_id=root.id AND revision.root_run_id=root.id AND revision.node_id=node.id
 AND revision.agent_id=agent.id AND revision.session_id=session.id AND revision.turn_id=turn.id
 AND revision.attempt=node.attempt AND revision.generation=lease.generation AND revision.input_digest=lease.input_digest
 AND revision.safe_snapshot->>'assistantScope'='NONE'
JOIN control_plane.integration_invocations i ON i.organization_id=root.organization_id AND i.run_id=root.id
 AND i.node_id=node.id AND i.created_at>=lease.created_at AND i.operation<>'github.repository.bundle.publish'
JOIN control_plane.integration_grants g ON g.id=i.grant_id AND g.organization_id=i.organization_id
JOIN control_plane.owner_gates gate ON gate.integration_invocation_id=i.id AND gate.organization_id=i.organization_id
 AND gate.root_run_id=root.id AND gate.project_id=root.project_id AND gate.scope_kind='PROJECT'
 AND gate.kubernetes_child_id IS NULL AND gate.created_at>=lease.created_at
JOIN control_plane.run_nodes decision ON decision.id=gate.node_id AND decision.organization_id=node.organization_id
 AND decision.root_run_id=root.id AND decision.run_id=root.id AND decision.parent_node_id=node.id AND decision.type='HUMAN_GATE'
JOIN control_plane.run_edges edge ON edge.organization_id=root.organization_id AND edge.root_run_id=root.id
 AND edge.source_node_id=node.id AND edge.target_node_id=decision.id AND edge.type='WAITING_FOR'
LEFT JOIN control_plane.integration_effect_receipts receipt ON receipt.id=i.effect_receipt_id
 AND receipt.invocation_id=i.id AND receipt.organization_id=i.organization_id
 AND receipt.effect_key=i.effect_key AND receipt.input_digest=i.input_digest AND receipt.result_summary=i.result_summary
WHERE node.organization_id=@organization_id::uuid AND node.id=@node_id::uuid
 AND node.type='AGENT_EXECUTION' AND node.owner_rework_gate_id IS NULL
 AND node.state='SUCCEEDED' AND node.finished_at IS NOT NULL
ORDER BY i.ref COLLATE "C";
