-- name: access_archive_role :one
UPDATE control_plane.application_roles r
SET state = 'ARCHIVED', version = version + 1, updated_at = clock_timestamp()
WHERE organization_id = @organization_id::uuid AND ref = @role_ref
  AND kind = 'CUSTOM' AND state = 'ACTIVE' AND version = @expected_version
  AND NOT EXISTS (
      SELECT 1
      FROM control_plane.application_role_versions mv
      JOIN control_plane.access_bindings mb ON mb.role_version_id = mv.id
      WHERE mv.role_id = r.id AND mb.presentation_kind = 'PROJECT_MEMBERSHIP'
  )
RETURNING version, updated_at
