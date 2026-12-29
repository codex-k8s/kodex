-- +goose Up
SET ROLE control_plane_owner;
CREATE INDEX owner_gates_execution_pauses ON control_plane.owner_gates(organization_id,root_run_id,created_at);

-- Учитываем только интервалы согласований внутри проверяемого графа. Объединение
-- исключает двойной учёт одновременных запросов. При делегировании пауза относится
-- к звеньям цепочки предков, но не к соседней работе.
-- +goose StatementBegin
CREATE FUNCTION control_plane.workflow_gate_pause(
    tenant uuid, root uuid, execution uuid, started timestamptz, checked_at timestamptz
) RETURNS interval LANGUAGE sql STABLE STRICT SET search_path=pg_catalog,control_plane AS $$
WITH RECURSIVE waits AS (
    SELECT n.run_id, greatest(g.created_at,started) AS opened,
           least(g.resolved_at,checked_at) AS closed, 0 AS depth
    FROM control_plane.owner_gates g
    JOIN control_plane.run_nodes n ON n.id=g.node_id AND n.organization_id=g.organization_id
      AND n.root_run_id=g.root_run_id AND n.type='HUMAN_GATE'
    WHERE g.organization_id=tenant AND g.root_run_id=root AND g.created_at<checked_at
      AND (g.resolved_at IS NULL OR g.resolved_at>started)
    UNION ALL
    SELECT r.parent_run_id,w.opened,w.closed,w.depth+1 FROM waits w
    JOIN control_plane.runs r ON r.id=w.run_id AND r.organization_id=tenant AND r.root_run_id=root
    WHERE execution<>root AND w.run_id<>execution AND r.parent_run_id IS NOT NULL AND w.depth<128
), grouped AS (
    SELECT range_agg(tstzrange(opened,closed,'[)')) AS periods
    FROM waits WHERE (execution=root OR run_id=execution) AND closed>opened
)
SELECT coalesce(sum(upper(period)-lower(period)),interval '0')
FROM grouped CROSS JOIN LATERAL unnest(periods) AS ranges(period)
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION control_plane.workflow_gate_pause(uuid,uuid,uuid,timestamptz,timestamptz) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION control_plane.workflow_gate_pause(uuid,uuid,uuid,timestamptz,timestamptz) TO control_plane_runtime;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION control_plane.runtime_execution_before_deadline(organization uuid, execution uuid) RETURNS boolean
LANGUAGE sql SET search_path=pg_catalog,control_plane AS $$
WITH RECURSIVE instant AS MATERIALIZED (SELECT clock_timestamp() AS checked_at), lineage AS (
    SELECT id,parent_run_id,root_run_id,organization_id,project_id,0 AS depth
    FROM control_plane.runs WHERE id=execution AND organization_id=organization
    UNION ALL
    SELECT parent.id,parent.parent_run_id,parent.root_run_id,parent.organization_id,parent.project_id,child.depth+1
    FROM lineage child JOIN control_plane.runs parent ON parent.id=child.parent_run_id
      AND parent.organization_id=child.organization_id AND parent.project_id IS NOT DISTINCT FROM child.project_id
    WHERE child.depth<128
), owners AS (SELECT id FROM lineage UNION SELECT root_run_id FROM lineage)
SELECT EXISTS(SELECT 1 FROM lineage) AND NOT EXISTS (
    SELECT 1 FROM lineage WHERE depth=128 AND parent_run_id IS NOT NULL
) AND NOT EXISTS (
    SELECT 1 FROM lineage child WHERE child.parent_run_id IS NOT NULL AND NOT EXISTS (
        SELECT 1 FROM control_plane.runs parent WHERE parent.id=child.parent_run_id
          AND parent.organization_id=child.organization_id AND parent.project_id IS NOT DISTINCT FROM child.project_id
    )
) AND NOT EXISTS (
    SELECT 1 FROM owners JOIN control_plane.runs run ON run.id=owners.id AND run.organization_id=organization
    CROSS JOIN instant
    WHERE run.execution_deadline_at<=instant.checked_at
      AND run.execution_deadline_at+control_plane.workflow_gate_pause(
          run.organization_id,run.root_run_id,run.id,run.execution_started_at,instant.checked_at)<=instant.checked_at
);
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION control_plane.runtime_execution_before_deadline(uuid,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION control_plane.runtime_execution_before_deadline(uuid,uuid) TO control_plane_runtime;
RESET ROLE;

-- +goose Down
-- Возврат старых часов может немедленно закрыть приостановленные запуски.
SELECT 1;
