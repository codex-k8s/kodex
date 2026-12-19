-- name: run_history_visibility :many
WITH selected_root AS MATERIALIZED (
    SELECT id, organization_id, initiated_by
    FROM control_plane.runs
    WHERE organization_id = @organization_id::uuid AND ref = @root_run_ref AND id = root_run_id
), family AS MATERIALIZED (
    SELECT run.id, run.ref, run.organization_id, run.project_id, run.root_run_id
    FROM selected_root root
    JOIN control_plane.runs run ON run.root_run_id = root.id AND run.organization_id = root.organization_id
), external_node_runs AS MATERIALIZED (
    SELECT DISTINCT node.run_id
    FROM selected_root root
    JOIN control_plane.run_edges edge ON edge.root_run_id = root.id AND edge.organization_id = root.organization_id
    CROSS JOIN LATERAL (VALUES (edge.source_node_id), (edge.target_node_id)) endpoint(node_id)
    JOIN control_plane.run_nodes node ON node.id = endpoint.node_id AND node.organization_id = root.organization_id
           AND node.root_run_id <> root.id
), related AS MATERIALIZED (
    SELECT run.*, true AS in_family FROM family run
    UNION
    SELECT child.id, child.ref, child.organization_id, child.project_id, child.root_run_id, false AS in_family
    FROM family parent
    JOIN control_plane.runs child ON child.parent_run_id = parent.id AND child.organization_id = parent.organization_id
           AND child.root_run_id <> parent.root_run_id
    UNION
    SELECT run.id, run.ref, run.organization_id, run.project_id, run.root_run_id, false AS in_family
    FROM external_node_runs endpoint
    JOIN control_plane.runs run ON run.id = endpoint.run_id
    JOIN selected_root root ON root.organization_id = run.organization_id AND run.root_run_id <> root.id
)
SELECT related.ref, related.in_family,
       EXISTS (
           SELECT 1 FROM control_plane.catalog_access_targets target
           WHERE target.organization_id = related.organization_id AND target.kind = 'RUN' AND target.id = related.id
             AND control_plane.catalog_resource_visible(related.organization_id, @actor_id::uuid, 'run.view',
                 target.kind, target.id, target.project_id, target.owner_id, target.related_ids, transaction_timestamp())
       ) AND (project.id IS NULL OR project.lifecycle = 'ACTIVE')
         AND (@authority_project_id::text = '' OR related.project_id = NULLIF(@authority_project_id::text, '')::uuid) AS visible,
       ARRAY(
          SELECT node.ref FROM control_plane.run_nodes node
          WHERE node.organization_id = related.organization_id
            AND node.root_run_id = related.root_run_id AND node.run_id = related.id
       ) AS node_refs,
       (SELECT initiated_by = @actor_id::uuid FROM selected_root) AS initiator
FROM related
LEFT JOIN control_plane.projects project ON project.id = related.project_id
