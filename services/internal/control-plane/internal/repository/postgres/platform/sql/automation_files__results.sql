-- name: automation_files__results :many
-- Источник только из каталога результатов завершённого запуска. Папка выбирается по целым сегментам.
WITH source AS MATERIALIZED (
 SELECT r.id,r.organization_id,r.project_id,r.finished_at,r.state,r.target_type,r.workflow_version_id
 FROM control_plane.runs r
 JOIN control_plane.projects p ON p.id=r.project_id AND p.organization_id=r.organization_id AND p.lifecycle='ACTIVE'
 JOIN control_plane.catalog_access_targets target ON target.organization_id=r.organization_id AND target.kind='RUN'
   AND target.id=r.id AND target.project_id=r.project_id
 WHERE r.organization_id=@organization_id::uuid AND r.project_id=@project_id::uuid AND p.ref=@project_ref
   AND r.ref=@run_ref AND r.root_run_id=r.id AND r.parent_run_id IS NULL
   AND r.state IN ('SUCCEEDED','FAILED','CANCELLED') AND r.finished_at IS NOT NULL
   AND control_plane.catalog_resource_visible(r.organization_id,@actor_id::uuid,'run.view','RUN',
       target.id,target.project_id,target.owner_id,target.related_ids,statement_timestamp(),false)
), publications AS (
 -- Прямые результаты сотрудника или координатора принадлежат самому корню.
 SELECT s.*,s.id AS producer_id,NULL::text AS accepted_ref,NULL::text AS accepted_revision,
        NULL::text AS accepted_digest,true AS visible
 FROM source s
 WHERE NOT EXISTS (SELECT 1 FROM control_plane.workflow_versions v WHERE v.id=s.workflow_version_id
      AND v.organization_id=s.organization_id AND v.spec->>'ExecutionMode'='SERVER_DAG_V1')
 UNION ALL
 -- Для серверных этапов отбираем только редакции из действующих квитанций владельца.
 SELECT s.*,child.id,pin.ref,pin.revision,pin.digest,
        control_plane.catalog_resource_visible(child.organization_id,@actor_id::uuid,'run.view','RUN',
            target.id,target.project_id,target.owner_id,target.related_ids,statement_timestamp(),false)
 FROM source s
 JOIN jsonb_to_recordset(@step_files::jsonb) AS pin(run text,ref text,revision text,digest text) ON true
 JOIN control_plane.runs child ON child.ref=pin.run AND child.organization_id=s.organization_id
   AND child.project_id=s.project_id AND child.root_run_id=s.id AND child.parent_run_id=s.id
   AND child.target_type='AGENT' AND child.state='SUCCEEDED' AND child.finished_at<=s.finished_at
 JOIN control_plane.catalog_access_targets target ON target.organization_id=child.organization_id AND target.kind='RUN'
   AND target.id=child.id AND target.project_id=child.project_id
 WHERE s.target_type='WORKFLOW' AND s.state='SUCCEEDED'
), wanted AS (
 SELECT * FROM jsonb_to_recordset(@selectors::jsonb) AS sel(path text,ref text,revision bigint)
)
SELECT h.id::text,h.ref,h.revision,h.version,h.file_name,h.media_type,h.size_bytes,h.digest,h.source,
       location.path,h.revision_ref,coalesce(content.object_key,''),coalesce(content.object_version,''),coalesce(content.object_etag,''),
       (source.visible AND h.scan_state='CLEAN' AND content.digest=h.digest AND content.size_bytes=h.size_bytes AND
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
FROM publications source
JOIN control_plane.artifact_heads head ON head.organization_id=source.organization_id AND head.project_id=source.project_id
 AND head.run_id=source.producer_id AND head.lifecycle_state='ACTIVE'
JOIN control_plane.artifact_history h ON h.id=head.id AND h.organization_id=source.organization_id AND h.project_id=source.project_id
 AND h.run_id=source.producer_id AND h.source IN ('AGENT_RESULT','INTEGRATION_RESULT') AND h.created_at<=source.finished_at
 AND (source.accepted_ref IS NULL OR (h.source='AGENT_RESULT' AND h.ref=source.accepted_ref
      AND h.revision_ref=source.accepted_revision AND h.digest=source.accepted_digest))
LEFT JOIN control_plane.artifact_revision_content content ON content.revision_id=h.revision_id
LEFT JOIN control_plane.vfs_result_files folder ON folder.artifact_id=head.id
CROSS JOIN LATERAL (SELECT coalesce(folder.folder_path||'/','')||h.file_name AS path) location
WHERE EXISTS (SELECT 1 FROM wanted WHERE
    (wanted.ref IS NULL AND (location.path=wanted.path OR starts_with(location.path,wanted.path||'/'))
     AND (source.accepted_ref IS NOT NULL OR NOT EXISTS (SELECT 1 FROM control_plane.artifact_revisions newer WHERE newer.artifact_id=head.id
       AND newer.created_at<=source.finished_at AND newer.revision>h.revision)))
 OR (wanted.ref=h.ref AND wanted.revision=h.revision AND wanted.path=location.path))
ORDER BY location.path,h.ref
LIMIT 201
FOR SHARE OF head;
