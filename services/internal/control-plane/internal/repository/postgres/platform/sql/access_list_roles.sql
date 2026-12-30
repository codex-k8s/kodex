-- name: access_list_roles :many
SELECT r.ref, r.kind, r.state, r.version, r.updated_at,
       rv.ref, rv.revision, rv.name, rv.description, rv.permission_keys,
       rv.allowed_scopes, rv.change_comment, rv.created_at,
       creator.ref, creator.display_name, creator.email_masked,
       count(DISTINCT b.id) FILTER (WHERE b.state = 'ACTIVE')::integer
FROM control_plane.application_roles r
JOIN control_plane.application_role_versions rv ON rv.id = r.current_version_id
JOIN control_plane.subjects creator ON creator.id = rv.created_by
LEFT JOIN control_plane.access_bindings b ON b.role_version_id = rv.id
WHERE r.organization_id = @organization_id::uuid
  AND (@include_archived OR r.state = 'ACTIVE')
  AND NOT EXISTS (
      SELECT 1
      FROM control_plane.application_role_versions mv
      JOIN control_plane.access_bindings mb ON mb.role_version_id = mv.id
      WHERE mv.role_id = r.id AND mb.presentation_kind = 'PROJECT_MEMBERSHIP'
  )
  AND (@query = '' OR rv.name ILIKE '%' || @query || '%'
                    OR rv.description ILIKE '%' || @query || '%'
                    OR rv.name = ANY(@query_aliases::text[])
                    OR rv.description = ANY(@query_aliases::text[]))
  AND (@cursor = '' OR r.ref > @cursor)
GROUP BY r.id, rv.id, creator.id
ORDER BY r.ref
LIMIT @limit
