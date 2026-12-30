-- name: workflow_evidence_deadline_wait :one
-- Дожидаемся фактического срока корня после всех закрытых согласований.
WITH instant AS MATERIALIZED (SELECT clock_timestamp() AS checked_at),
deadline AS (
    SELECT run.execution_deadline_at, instant.checked_at,
           control_plane.workflow_gate_pause(run.organization_id, run.root_run_id,
               run.id, run.execution_started_at, instant.checked_at) AS paused
    FROM control_plane.runs run CROSS JOIN instant
    WHERE run.ref=$1 AND run.id=run.root_run_id AND run.execution_deadline_at IS NOT NULL
)
SELECT greatest(0, ceil(extract(epoch FROM (execution_deadline_at + paused - checked_at)) * 1000))::bigint,
       paused > interval '0'
FROM deadline;
