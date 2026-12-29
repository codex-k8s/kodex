-- name: catalog_artifacts_count :one
SELECT count(*)
FROM control_plane.artifacts ar
WHERE ar.organization_id=@organization_id::uuid
  AND control_plane.kubernetes_capture_artifact_visible(ar.organization_id,@actor_id::uuid,ar.id)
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
  AND (@authority_project = '' OR ar.project_id = NULLIF(@authority_project,'')::uuid)
  AND ((@snapshot_role IN ('OWNER','ADMINISTRATOR') AND control_plane.private_chat_allowed(ar.organization_id,@actor_id::uuid,'ARTIFACT',ar.id))
       OR EXISTS (SELECT 1 FROM control_plane.catalog_access_targets target
      WHERE target.organization_id=ar.organization_id AND target.kind='ARTIFACT' AND target.id=ar.id
        AND control_plane.catalog_resource_visible(ar.organization_id, @actor_id::uuid, 'artifact.view', target.kind,
            target.id, target.project_id, target.owner_id, target.related_ids, transaction_timestamp())))
