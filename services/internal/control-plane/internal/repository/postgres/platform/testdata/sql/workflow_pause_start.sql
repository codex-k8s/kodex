-- name: workflow_pause_start :one
SELECT execution_started_at+control_plane.workflow_gate_pause(
    organization_id,root_run_id,id,execution_started_at,clock_timestamp())
FROM control_plane.runs WHERE ref=$1;
