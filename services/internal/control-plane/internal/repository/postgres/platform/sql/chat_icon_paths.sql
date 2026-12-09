-- name: chat_icon_paths :many
WITH candidate AS (
    SELECT p.ref,p.id AS project_id,p.icon_revision_id
    FROM control_plane.projects p
    WHERE @resource_kind='PROJECT' AND p.organization_id=@organization_id::uuid
      AND p.ref=ANY(@refs::text[]) AND p.lifecycle='ACTIVE'
    UNION ALL
    SELECT w.ref,p.id,w.icon_revision_id
    FROM control_plane.workflows w
    JOIN control_plane.projects p ON p.id=w.project_id AND p.organization_id=w.organization_id
    WHERE @resource_kind='WORKFLOW' AND w.organization_id=@organization_id::uuid
      AND w.ref=ANY(@refs::text[]) AND p.lifecycle='ACTIVE'
)
SELECT candidate.ref, icon.ref, icon.revision_ref
FROM candidate
JOIN control_plane.artifact_history icon ON icon.revision_id=candidate.icon_revision_id
  AND icon.project_id=candidate.project_id AND icon.organization_id=@organization_id::uuid
JOIN control_plane.catalog_access_targets target ON target.organization_id=icon.organization_id
  AND target.kind='ARTIFACT' AND target.id=icon.id
WHERE (@authority_project='' OR candidate.project_id=NULLIF(@authority_project,'')::uuid)
  AND icon.lifecycle_state='ACTIVE' AND icon.scan_state='CLEAN' AND icon.preview_state='AVAILABLE'
  AND icon.media_type IN ('image/jpeg','image/png','image/webp') AND icon.size_bytes BETWEEN 1 AND 5242880
  AND control_plane.catalog_resource_visible(icon.organization_id,@actor_id::uuid,'artifact.view',target.kind,
      target.id,target.project_id,target.owner_id,target.related_ids,statement_timestamp())
  AND control_plane.catalog_resource_visible(icon.organization_id,@actor_id::uuid,'artifact.download',target.kind,
      target.id,target.project_id,target.owner_id,target.related_ids,statement_timestamp());
