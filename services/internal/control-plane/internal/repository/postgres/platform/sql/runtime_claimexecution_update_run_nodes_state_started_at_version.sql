-- name: runtime_claimexecution_update_run_nodes_state_started_at_version :one
WITH cleared_queue AS (
    UPDATE control_plane.runs root
    SET state = 'RUNNING', started_at = COALESCE(root.started_at, root.execution_started_at, clock_timestamp()),
        presentation_metadata = root.presentation_metadata - 'runtimeQueueReason', version = version + 1
    WHERE root.id = (SELECT node.root_run_id FROM control_plane.run_nodes node WHERE node.id = $1::uuid)
      AND root.state IN ('QUEUED', 'RUNNING')
      AND (root.presentation_metadata ? 'runtimeQueueReason' OR root.state = 'QUEUED')
    RETURNING root.id, root.started_at
), started_root_node AS (
    UPDATE control_plane.run_nodes node
    SET state = 'RUNNING', started_at = COALESCE(node.started_at, root.started_at),
        version = node.version + 1
    FROM cleared_queue root
    WHERE node.root_run_id = root.id AND node.type = 'ROOT_PROCESS' AND node.state = 'QUEUED'
    RETURNING node.ref
), started_child AS (
    UPDATE control_plane.runs run
    SET state = 'RUNNING', started_at = COALESCE(run.started_at, run.execution_started_at, clock_timestamp()),
        version = run.version + 1
    FROM control_plane.run_nodes node
    WHERE node.id = $1::uuid AND run.id = node.run_id AND run.id <> node.root_run_id
      AND run.state = 'QUEUED'
), started_turn AS (
    UPDATE control_plane.session_turns turn
    SET state = 'RUNNING',
        started_at = COALESCE(turn.started_at, clock_timestamp())
    FROM control_plane.run_nodes node
    WHERE node.id = $1::uuid
      AND node.turn_id = turn.id
      AND node.organization_id = turn.organization_id
      AND turn.state = 'QUEUED'
), started_execution_node AS (
    UPDATE control_plane.run_nodes
    SET state = 'RUNNING',
        progress_summary = 'i18n:WORKLOAD_STARTING',
        started_at = COALESCE(started_at, clock_timestamp()),
        version = version + 1
    WHERE id = $1::uuid
)
SELECT COALESCE((SELECT ref FROM started_root_node), '');
