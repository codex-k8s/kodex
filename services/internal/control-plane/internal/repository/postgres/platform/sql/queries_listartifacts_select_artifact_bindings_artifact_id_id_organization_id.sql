-- name: queries_listartifacts_select_artifact_bindings_artifact_id_id_organization_id :many
-- Отбираем доступные файлы до сортировки и ограничения страницы.
-- Привязки и папки понадобятся только для возвращаемых строк.
WITH candidates AS MATERIALIZED (
  SELECT ar.id, ar.organization_id, ar.created_at, ar.ref
  FROM control_plane.artifacts ar
  WHERE ar.organization_id=@organization_id::uuid
  -- Сверяем уникальные ссылки один раз, чтобы отфильтровать чужие запуски
  -- до дорогой проверки доступа к каждому оставшемуся файлу.
  AND (@project_ref='' OR ar.project_id=(
      SELECT project.id FROM control_plane.projects project
      WHERE project.organization_id=@organization_id::uuid AND project.ref=@project_ref))
  AND (@project_folder='' OR COALESCE((
       SELECT f.path FROM control_plane.project_file_locations l
       JOIN control_plane.project_file_folders f ON f.id=l.folder_id AND f.project_id=ar.project_id
       WHERE l.artifact_id=ar.id),'/projects/'||@project_ref||'/files')=@project_folder)
  AND (@run_ref='' OR ar.run_id=(
      SELECT target.id FROM control_plane.catalog_access_targets target
      WHERE target.organization_id=@organization_id::uuid AND target.kind='RUN' AND target.ref=@run_ref
        AND control_plane.catalog_resource_visible(target.organization_id,@actor_id::uuid,'run.view','RUN',
            target.id,target.project_id,target.owner_id,target.related_ids,transaction_timestamp(),false)))
  AND (@query='' OR strpos(lower(ar.file_name),lower(@query)) > 0)
  AND ar.lifecycle_state=@lifecycle_state
  AND (@scan_state='' OR ar.scan_state=@scan_state)
  AND (@source_kind='' OR ar.source=@source_kind)
  AND (cardinality(@source_kinds::text[])=0 OR ar.source=ANY(@source_kinds::text[]))
  AND (
    @artifact_type=''
    OR (@artifact_type='IMAGE' AND ar.media_type LIKE 'image/%')
    OR (@artifact_type='DOCUMENT' AND (
      ar.media_type='application/pdf'
      OR ar.media_type LIKE '%officedocument%'
      OR lower(ar.file_name) ~ '\.(doc|docx|odt|ppt|pptx|csv|ods|xls|xlsx)$'
    ))
    OR (@artifact_type='TEXT' AND NOT (
      ar.media_type LIKE 'image/%'
      OR ar.media_type='application/pdf'
      OR ar.media_type LIKE '%officedocument%'
      OR lower(ar.file_name) ~ '\.(doc|docx|odt|ppt|pptx|csv|ods|xls|xlsx)$'
    ))
  )
  AND (@cursor_ref = '' OR (ar.created_at, ar.ref) < (@cursor_created_at::timestamptz, @cursor_ref))
  AND (@authority_project = '' OR ar.project_id = NULLIF(@authority_project,'')::uuid)
  AND control_plane.kubernetes_capture_artifact_visible(ar.organization_id,@actor_id::uuid,ar.id)
    AND ((@snapshot_role IN ('OWNER','ADMINISTRATOR') AND control_plane.private_chat_allowed(ar.organization_id,@actor_id::uuid,'ARTIFACT',ar.id))
       OR EXISTS (SELECT 1 FROM control_plane.catalog_access_targets target
      WHERE target.organization_id=ar.organization_id AND target.kind='ARTIFACT' AND target.id=ar.id
        AND control_plane.catalog_resource_visible(ar.organization_id, @actor_id::uuid, 'artifact.view', target.kind,
            target.id, target.project_id, target.owner_id, target.related_ids, transaction_timestamp())))
), page AS MATERIALIZED (
  SELECT ar.id FROM candidates ar
  ORDER BY ar.created_at DESC, ar.ref DESC
  LIMIT @limit
)
SELECT ar.ref,COALESCE(p.ref,''),COALESCE(r.ref,''),COALESCE(s.ref,''),COALESCE(n.ref,''),ar.file_name,
       COALESCE((SELECT folder.folder_path FROM control_plane.vfs_result_files folder
            WHERE folder.artifact_id=ar.id AND r.id IS NOT NULL),
       (SELECT f.path FROM control_plane.project_file_locations l
        JOIN control_plane.project_file_folders f ON f.id=l.folder_id AND f.project_id=ar.project_id
        WHERE l.artifact_id=ar.id),''),ar.media_type,ar.digest,ar.scan_state,ar.preview_state,
       ar.source,ar.current_revision_ref,
       ar.size_bytes,ar.revision,ar.version,ar.lifecycle_state,ar.created_at,ar.deleted_at,ar.purge_after,
       COALESCE((SELECT array_agg(b.target_ref ORDER BY b.created_at) FROM control_plane.artifact_bindings b WHERE b.artifact_id=ar.id AND b.target_kind='KNOWLEDGE'),'{}'),
       control_plane.private_file_origin_allowed(ar.organization_id,@actor_id::uuid,ar.id) AS original_access
FROM page JOIN control_plane.artifacts ar ON ar.id=page.id
LEFT JOIN control_plane.projects p ON p.id=ar.project_id
-- Доступ к файлу не даёт права на его запуск, сессию, узел и каталог.
LEFT JOIN control_plane.runs r ON r.id=ar.run_id AND r.organization_id=ar.organization_id
  AND EXISTS (
      SELECT FROM control_plane.catalog_access_targets target
      WHERE target.organization_id=ar.organization_id AND target.kind='RUN' AND target.id=r.id
        AND control_plane.catalog_resource_visible(ar.organization_id,@actor_id::uuid,'run.view','RUN',
            target.id,target.project_id,target.owner_id,target.related_ids,transaction_timestamp(),false))
LEFT JOIN control_plane.sessions s ON s.id=r.session_id AND s.organization_id=r.organization_id
LEFT JOIN control_plane.run_nodes n ON n.id=ar.node_id AND n.run_id=r.id AND n.organization_id=r.organization_id
ORDER BY ar.created_at DESC, ar.ref DESC
