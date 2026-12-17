-- name: runtime_artifact_limits :one
SELECT COALESCE(revision.safe_snapshot #> '{environmentPolicy,resources,workspace_limits}', 'null'::jsonb)
FROM control_plane.runtime_revisions revision
WHERE revision.organization_id = $1 AND revision.id = $2
  AND revision.run_id = $3 AND revision.node_id = $4 AND revision.generation = $5
