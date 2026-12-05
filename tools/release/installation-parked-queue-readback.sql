-- name: maintenance_parked_queue_readback :one
-- Запрос выполняется в одной транзакции REPEATABLE READ READ ONLY.
WITH inspected_roots AS MATERIALIZED (
    SELECT root.id, root.organization_id, root.state,
           EXISTS (
               SELECT 1
               FROM control_plane.run_nodes node
               JOIN control_plane.runtime_leases lease ON lease.node_id = node.id
                   AND lease.run_id = node.run_id AND lease.organization_id = node.organization_id
               WHERE node.root_run_id = root.id AND node.organization_id = root.organization_id
           ) AS has_lease
    FROM control_plane.runs root
    WHERE root.id = root.root_run_id AND root.state IN ('QUEUED', 'RUNNING', 'WAITING_HUMAN', 'CANCELLING')
), parked AS MATERIALIZED (
    SELECT id, organization_id
    FROM inspected_roots
    WHERE state IN ('QUEUED', 'RUNNING') AND NOT has_lease
), run_set AS MATERIALIZED (
    SELECT run.id, run.organization_id, run.project_id, run.session_id, run.root_run_id,
           run.parent_run_id, run.workflow_version_id, run.state, run.attempt, run.version,
           run.graph_revision, run.event_sequence
    FROM parked
    JOIN control_plane.runs run ON run.root_run_id = parked.id AND run.organization_id = parked.organization_id
), node_set AS MATERIALIZED (
    SELECT node.id, node.organization_id, node.root_run_id, node.run_id, node.parent_node_id,
           node.turn_id, node.agent_id, node.type, node.state, node.attempt, node.version,
           node.materialization_state
    FROM parked
    JOIN control_plane.run_nodes node ON node.root_run_id = parked.id AND node.organization_id = parked.organization_id
), turn_set AS MATERIALIZED (
    SELECT turn.id, turn.organization_id, turn.session_id, turn.run_id,
           turn.turn_number, turn.actor_kind, turn.state
    FROM run_set
    JOIN control_plane.session_turns turn ON turn.run_id = run_set.id AND turn.organization_id = run_set.organization_id
), edge_set AS MATERIALIZED (
    SELECT edge.id, edge.organization_id, edge.root_run_id, edge.source_node_id, edge.target_node_id, edge.type
    FROM parked
    JOIN control_plane.run_edges edge ON edge.root_run_id = parked.id AND edge.organization_id = parked.organization_id
), queue AS (
    SELECT jsonb_build_object(
        'runs', COALESCE((SELECT jsonb_agg(to_jsonb(row) ORDER BY row.id) FROM run_set row), '[]'::jsonb),
        'nodes', COALESCE((SELECT jsonb_agg(to_jsonb(row) ORDER BY row.id) FROM node_set row), '[]'::jsonb),
        'turns', COALESCE((SELECT jsonb_agg(to_jsonb(row) ORDER BY row.id) FROM turn_set row), '[]'::jsonb),
        'edges', COALESCE((SELECT jsonb_agg(to_jsonb(row) ORDER BY row.id) FROM edge_set row), '[]'::jsonb)
    ) AS graph
)
SELECT jsonb_build_object(
    'profile', 'INSTALLATION_PARKED_QUEUE_V1',
    'database', current_database(),
    'readOnly', current_setting('transaction_read_only'),
    'schemaHead', (SELECT max(version_id) FROM public.goose_db_version WHERE is_applied),
    'maintenanceEnabled', maintenance.enabled,
    'maintenanceVersion', maintenance.version,
    'parkedRoots', (SELECT count(*) FROM parked),
    'unfinishedRoots', (SELECT count(*) FROM inspected_roots) - (SELECT count(*) FROM parked),
    'parkedQueuedNodes', (SELECT count(*) FROM node_set WHERE state IN ('QUEUED', 'RUNNING', 'WAITING')),
    'parkedQueuedTurns', (SELECT count(*) FROM turn_set WHERE state IN ('QUEUED', 'RUNNING')),
    'activeLeases', (SELECT count(*) FROM control_plane.runtime_leases WHERE state = 'CLAIMED'),
    'openOwnerGates', (SELECT count(*) FROM control_plane.owner_gates WHERE state = 'OPEN'),
    'queueSHA256', encode(sha256(convert_to(queue.graph::text, 'UTF8')), 'hex')
)
FROM control_plane.installation_maintenance maintenance CROSS JOIN queue
WHERE maintenance.singleton;
