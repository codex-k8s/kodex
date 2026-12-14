-- name: model_input_snapshot_access :one
SELECT EXISTS (
    SELECT 1
    FROM control_plane.runs run
    LEFT JOIN control_plane.projects project ON project.organization_id = run.organization_id AND project.id = run.project_id
    WHERE run.organization_id = @organization_id::uuid AND run.id = @run_id::uuid
      AND (run.project_id IS NULL OR project.lifecycle = 'ACTIVE')
);
