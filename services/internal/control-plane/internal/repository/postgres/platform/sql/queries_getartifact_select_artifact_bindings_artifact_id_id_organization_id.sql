-- name: queries_getartifact_select_artifact_bindings_artifact_id_id_organization_id :one
SELECT ar.ref,COALESCE(p.ref,''),COALESCE(r.ref,''),COALESCE(s.ref,''),COALESCE(n.ref,''),ar.file_name,
       COALESCE((SELECT folder.folder_path FROM control_plane.vfs_result_files folder
            WHERE folder.artifact_id=ar.id AND r.id IS NOT NULL),
       (SELECT f.path FROM control_plane.project_file_locations l
        JOIN control_plane.project_file_folders f ON f.id=l.folder_id AND f.project_id=ar.project_id
        WHERE l.artifact_id=ar.id),''),ar.media_type,ar.digest,ar.scan_state,ar.preview_state,
       ar.source,ar.current_revision_ref,
       ar.size_bytes,ar.revision,ar.version,ar.lifecycle_state,ar.created_at,ar.deleted_at,ar.purge_after,
       COALESCE((SELECT array_agg(b.target_ref ORDER BY b.created_at) FROM control_plane.artifact_bindings b WHERE b.artifact_id=ar.id AND b.target_kind='KNOWLEDGE'),'{}'),
       ($3 IN ('OWNER','ADMINISTRATOR') OR (ar.project_id IS NULL AND ar.created_by=$4::uuid) OR EXISTS(
         SELECT 1 FROM control_plane.memberships manage_membership
         WHERE manage_membership.project_id=ar.project_id
           AND manage_membership.subject_id=$4::uuid
           AND manage_membership.active
           AND 'MANAGE_ARTIFACTS'=ANY(manage_membership.permissions)
       ))
FROM control_plane.artifacts ar
LEFT JOIN control_plane.projects p ON p.id=ar.project_id
-- Доступ к файлу не даёт права на его запуск, сессию, узел и каталог.
LEFT JOIN control_plane.runs r ON r.id=ar.run_id AND r.organization_id=ar.organization_id
  AND EXISTS (
      SELECT FROM control_plane.catalog_access_targets target
      WHERE target.organization_id=ar.organization_id AND target.kind='RUN' AND target.id=r.id
        AND control_plane.catalog_resource_visible(ar.organization_id,$4::uuid,'run.view','RUN',
            target.id,target.project_id,target.owner_id,target.related_ids,transaction_timestamp(),false))
LEFT JOIN control_plane.sessions s ON s.id=r.session_id AND s.organization_id=r.organization_id
LEFT JOIN control_plane.run_nodes n ON n.id=ar.node_id AND n.run_id=r.id AND n.organization_id=r.organization_id
WHERE ar.organization_id=$1::uuid
  AND ar.ref=$2
  AND EXISTS (
    SELECT 1 FROM control_plane.catalog_access_targets target
    WHERE target.organization_id=ar.organization_id AND target.kind='ARTIFACT' AND target.id=ar.id
      AND control_plane.catalog_resource_visible(ar.organization_id,$4::uuid,'artifact.view',target.kind,
          target.id,target.project_id,target.owner_id,target.related_ids,transaction_timestamp())
  )
