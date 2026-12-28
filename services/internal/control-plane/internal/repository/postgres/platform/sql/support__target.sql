-- name: support__target :one
SELECT s.id::text, s.display_name, statement_timestamp()
FROM control_plane.subjects s
WHERE s.organization_id=$1::uuid AND s.ref=$2 AND s.id<>$3::uuid AND s.active AND s.kind='USER'
  AND EXISTS (SELECT 1 FROM control_plane.memberships m
      WHERE m.organization_id=s.organization_id AND m.subject_id=s.id AND m.project_id IS NULL
        AND m.active AND m.role NOT IN ('OWNER','ADMIN','ADMINISTRATOR'))
  AND NOT EXISTS (
      SELECT 1 FROM control_plane.access_bindings b
      JOIN control_plane.application_role_versions rv ON rv.id=b.role_version_id
      JOIN control_plane.application_roles r ON r.id=rv.role_id
      WHERE b.organization_id=s.organization_id AND b.state='ACTIVE' AND r.state='ACTIVE'
        AND b.scope_kind='ORGANIZATION'
        AND (r.stable_key IN ('OWNER','ADMINISTRATOR') OR
            rv.permission_keys && ARRAY['support.view','chat.overview','access.manage','organization.manage']::text[])
        AND (b.valid_from IS NULL OR b.valid_from<=clock_timestamp())
        AND (b.valid_until IS NULL OR b.valid_until>clock_timestamp())
        AND (b.subject_id=s.id OR b.oidc_group_id IN (
            SELECT gm.group_id FROM control_plane.oidc_group_memberships gm
            WHERE gm.organization_id=s.organization_id AND gm.subject_id=s.id))
  )
FOR SHARE OF s;
