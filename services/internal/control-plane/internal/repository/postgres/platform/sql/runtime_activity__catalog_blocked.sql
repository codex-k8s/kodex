-- name: runtime_activity__catalog_blocked :one
-- Незавершённое чтение расходует попытку даже после утраты подтверждения.
-- Подтверждённое чтение той же страницы позволяет начать новую серию.
SELECT count(*) = 2 AND bool_and(recent.state = 'RUNNING')
FROM (
    SELECT event.tool_call ->> 'state' AS state
    FROM control_plane.run_events AS event
    WHERE event.organization_id = @organization_id::uuid
      AND event.root_run_id = @root_run_id::uuid
      AND event.node_ref = @node_ref
      AND event.safe_delta -> 'Execution' ->> 'TurnRef' = @turn_ref
      AND (event.safe_delta -> 'Execution' ->> 'Attempt')::integer = @attempt
      AND event.tool_call ->> 'tool' = 'get_workflow_catalog'
      AND event.tool_call -> 'safeParameters' ->> 'catalogRequestMAC' = @request_mac
      AND event.tool_call ->> 'state' IN ('RUNNING', 'SUCCEEDED')
    ORDER BY event.sequence DESC
    LIMIT 2
) AS recent
