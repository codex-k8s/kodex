-- name: project_file_location :exec
INSERT INTO control_plane.project_file_locations(artifact_id,folder_id)
SELECT a.id,f.id FROM control_plane.artifact_heads a
JOIN control_plane.projects p ON p.id=a.project_id AND p.organization_id=a.organization_id
LEFT JOIN control_plane.project_file_folders f ON f.project_id=a.project_id AND f.path=@folder_path
WHERE a.organization_id=@organization_id::uuid AND a.ref=@artifact_ref
  AND (f.id IS NOT NULL OR @folder_path='/projects/'||p.ref||'/files');
