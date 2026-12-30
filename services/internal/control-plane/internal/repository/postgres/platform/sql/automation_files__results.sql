-- name: automation_files__results :many
-- Источник только из каталога результатов завершённого запуска. Папка выбирается по целым сегментам.
WITH source AS MATERIALIZED (
 SELECT r.id,r.organization_id,r.project_id,r.finished_at
 FROM control_plane.runs r
 JOIN control_plane.projects p ON p.id=r.project_id AND p.organization_id=r.organization_id AND p.lifecycle='ACTIVE'
 JOIN control_plane.catalog_access_targets target ON target.organization_id=r.organization_id AND target.kind='RUN'
   AND target.id=r.id AND target.project_id=r.project_id
 WHERE r.organization_id=@organization_id::uuid AND r.project_id=@project_id::uuid AND p.ref=@project_ref
   AND r.ref=@run_ref AND r.root_run_id=r.id AND r.parent_run_id IS NULL
   AND r.state IN ('SUCCEEDED','FAILED','CANCELLED') AND r.finished_at IS NOT NULL
   AND control_plane.catalog_resource_visible(r.organization_id,@actor_id::uuid,'run.view','RUN',
       target.id,target.project_id,target.owner_id,target.related_ids,statement_timestamp(),false)
), wanted AS (
 SELECT * FROM jsonb_to_recordset(@selectors::jsonb) AS sel(path text,ref text,revision bigint)
)
SELECT h.id::text,h.ref,h.revision,h.version,h.file_name,h.media_type,h.size_bytes,h.digest,h.source,
       location.path,h.revision_ref,coalesce(content.object_key,''),coalesce(content.object_version,''),coalesce(content.object_etag,''),
       (h.scan_state='CLEAN' AND content.digest=h.digest AND content.size_bytes=h.size_bytes AND
        control_plane.private_file_origin_allowed(h.organization_id,@actor_id::uuid,h.id) AND EXISTS (
          SELECT 1 FROM control_plane.catalog_access_targets target
          WHERE target.organization_id=h.organization_id AND target.kind='ARTIFACT'
            AND target.id=h.id AND target.project_id=h.project_id
            AND control_plane.catalog_resource_visible(h.organization_id,@actor_id::uuid,'artifact.view','ARTIFACT',
                target.id,target.project_id,target.owner_id,target.related_ids,statement_timestamp(),false)
            AND control_plane.catalog_resource_visible(h.organization_id,@actor_id::uuid,'artifact.download','ARTIFACT',
                target.id,target.project_id,target.owner_id,target.related_ids,statement_timestamp(),false)
            AND (NOT @bind::boolean OR control_plane.catalog_resource_visible(h.organization_id,@actor_id::uuid,'artifact.bind','ARTIFACT',
                target.id,target.project_id,target.owner_id,target.related_ids,statement_timestamp(),false))
       )) IS TRUE AS allowed
FROM source
JOIN control_plane.artifact_heads head ON head.organization_id=source.organization_id AND head.project_id=source.project_id
 AND head.run_id=source.id AND head.lifecycle_state='ACTIVE'
JOIN control_plane.artifact_history h ON h.id=head.id AND h.organization_id=source.organization_id AND h.project_id=source.project_id
 AND h.run_id=source.id AND h.source IN ('AGENT_RESULT','INTEGRATION_RESULT') AND h.created_at<=source.finished_at
LEFT JOIN control_plane.artifact_revision_content content ON content.revision_id=h.revision_id
LEFT JOIN control_plane.vfs_result_files folder ON folder.artifact_id=head.id
CROSS JOIN LATERAL (SELECT coalesce(folder.folder_path||'/','')||h.file_name AS path) location
WHERE EXISTS (SELECT 1 FROM wanted WHERE
    (wanted.ref IS NULL AND (location.path=wanted.path OR starts_with(location.path,wanted.path||'/'))
     AND NOT EXISTS (SELECT 1 FROM control_plane.artifact_revisions newer WHERE newer.artifact_id=head.id
       AND newer.created_at<=source.finished_at AND newer.revision>h.revision))
 OR (wanted.ref=h.ref AND wanted.revision=h.revision AND wanted.path=location.path))
ORDER BY location.path,h.ref
LIMIT 201
FOR SHARE OF head;
