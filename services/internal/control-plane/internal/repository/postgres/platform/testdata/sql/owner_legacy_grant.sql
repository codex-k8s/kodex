-- name: owner_legacy_grant :one
INSERT INTO control_plane.application_role_versions
    (ref, organization_id, role_id, revision, name, description, permission_keys,
     allowed_scopes, change_comment, created_by)
SELECT @version_ref, r.organization_id, r.id, rv.revision + 1, rv.name, rv.description,
       ARRAY(SELECT key FROM unnest(rv.permission_keys) key
             WHERE key NOT IN ('provider.route.approve', 'chat.overview', 'support.view')),
       rv.allowed_scopes, rv.change_comment, rv.created_by
FROM control_plane.application_roles r
JOIN control_plane.application_role_versions rv ON rv.id = r.current_version_id
WHERE r.organization_id = @organization_id::uuid AND r.kind = 'SYSTEM' AND r.stable_key = 'OWNER'
RETURNING ref
