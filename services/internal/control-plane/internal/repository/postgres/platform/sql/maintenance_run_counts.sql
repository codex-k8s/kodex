-- name: maintenance_run_counts :one
WITH relevant AS (
    SELECT root.id,root.organization_id,root.state
    FROM control_plane.runs root
    WHERE root.id=root.root_run_id
      AND root.state IN ('QUEUED','RUNNING','WAITING_HUMAN','CANCELLING')
), execution AS (
    SELECT root.state='CANCELLING' OR EXISTS (
        SELECT 1
        FROM control_plane.run_nodes node
        JOIN control_plane.runtime_leases lease ON lease.node_id=node.id
          AND lease.run_id=node.run_id AND lease.organization_id=node.organization_id
        WHERE node.root_run_id=root.id AND node.organization_id=root.organization_id
    ) AS started
    FROM relevant root
)
SELECT count(*) FILTER (WHERE started),count(*) FILTER (WHERE NOT started)
FROM execution;
