-- name: chat_text_review__request :one
-- Поиск ограничен текущей арендой, включая случай повторной выдачи того же хода.
SELECT e.tool_call->'safeParameters' FROM control_plane.run_events e
JOIN control_plane.runtime_leases lease ON lease.id=@lease_id::uuid AND lease.organization_id=e.organization_id
WHERE e.organization_id=@organization_id::uuid AND e.root_run_id=@root_id::uuid
    AND e.node_ref=@node_ref AND e.type='TOOL_CALL_RECORDED' AND e.occurred_at>=lease.created_at
    AND e.safe_delta#>>'{Execution,TurnRef}'=@turn_ref
    AND e.tool_call->>'tool'='request_text_review' AND e.tool_call->>'state'='SUCCEEDED'
    AND e.tool_call->>'capabilityRef'='platform.gate.request'
ORDER BY e.sequence DESC LIMIT 1;
