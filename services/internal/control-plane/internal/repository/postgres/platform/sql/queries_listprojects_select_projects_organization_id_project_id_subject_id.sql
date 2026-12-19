-- name: queries_listprojects_select_projects_organization_id_project_id_subject_id :many
SELECT p.ref,p.name,p.purpose,p.language,p.lifecycle,p.version,p.created_at,p.updated_at
FROM control_plane.projects p
WHERE p.organization_id=@organization_id::uuid
  AND p.lifecycle='ACTIVE'
  AND (@authority_project='' OR p.id=NULLIF(@authority_project,'')::uuid)
  AND EXISTS (
      SELECT 1 FROM control_plane.catalog_access_targets target
      WHERE target.organization_id=p.organization_id AND target.kind='PROJECT' AND target.id=p.id
        AND control_plane.catalog_resource_visible(p.organization_id,@actor_id::uuid,'project.view',target.kind,
            target.id,target.project_id,target.owner_id,target.related_ids,statement_timestamp())
  )
  AND (@query='' OR p.name ILIKE '%'||@query||'%' OR p.purpose ILIKE '%'||@query||'%')
  AND (@cursor_at='' OR (p.updated_at,p.ref) < (NULLIF(@cursor_at,'')::timestamptz,@cursor_ref))
ORDER BY p.updated_at DESC,p.ref DESC
LIMIT @page_size
