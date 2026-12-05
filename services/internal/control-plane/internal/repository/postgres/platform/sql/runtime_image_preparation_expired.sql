-- name: runtime_image_preparation_expired :many
SELECT node.id::text, run.id::text, run.ref, root.id::text,
       project.id::text, project.ref, preparation.ref
FROM control_plane.run_nodes node
JOIN control_plane.runtime_image_preparations preparation
  ON preparation.organization_id = node.organization_id AND preparation.node_id = node.id
JOIN control_plane.runs run
  ON run.organization_id = node.organization_id AND run.id = node.run_id AND run.root_run_id = node.root_run_id
JOIN control_plane.runs root ON root.organization_id = run.organization_id AND root.id = run.root_run_id
  AND root.root_run_id = root.id AND root.project_id = run.project_id
JOIN control_plane.projects project ON project.organization_id = run.organization_id AND project.id = run.project_id
WHERE node.organization_id = @organization_id::uuid
  AND node.type = 'AGENT_EXECUTION' AND node.state = 'QUEUED'
  AND run.state IN ('QUEUED', 'RUNNING') AND root.state IN ('QUEUED', 'RUNNING', 'WAITING_HUMAN')
  AND preparation.state = 'OPEN' AND preparation.deadline_at <= statement_timestamp()
  AND preparation.execution_attempt = node.attempt
  AND preparation.execution_generation = (
      SELECT COALESCE(max(lease.generation), 0) + 1
      FROM control_plane.runtime_leases lease
      WHERE lease.organization_id = node.organization_id AND lease.node_id = node.id
  )
ORDER BY preparation.deadline_at, node.id
FOR UPDATE OF node SKIP LOCKED
LIMIT @limit;
