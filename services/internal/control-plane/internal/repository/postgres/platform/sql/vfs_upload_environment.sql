-- name: vfs_upload_environment :one
SELECT environment.ref, environment.name, environment.version, revision.id::text, environment.state='ACTIVE'
FROM control_plane.runtime_environment_sets environment
JOIN control_plane.runtime_environment_versions revision ON revision.id=environment.current_version_id
  AND revision.environment_set_id=environment.id AND revision.organization_id=environment.organization_id
WHERE environment.organization_id=@organization_id::uuid AND environment.project_id=@project_id::uuid
  AND environment.ref=@target_ref AND (environment.state='ACTIVE' OR @allow_removal)
