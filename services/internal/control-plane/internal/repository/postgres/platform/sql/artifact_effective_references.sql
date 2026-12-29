-- name: artifact_effective_references :many
SELECT artifact.ref, artifact.version, artifact.lifecycle_state, artifact.scan_state, ARRAY(
    SELECT permission FROM unnest(ARRAY['artifact.download','artifact.bind','artifact.delete','artifact.restore','artifact.purge']) permission
    WHERE @include_actions::boolean
      AND (permission='artifact.download' OR control_plane.private_file_origin_allowed(@organization_id::uuid,@actor_id::uuid,artifact.id))
      AND control_plane.catalog_resource_visible(@organization_id::uuid,@actor_id::uuid,permission,
        target.kind,target.id,target.project_id,target.owner_id,target.related_ids,transaction_timestamp())
), COALESCE(folder.folder_path,''), COALESCE(r.ref,''), COALESCE(s.ref,''), COALESCE(n.ref,'')
FROM control_plane.catalog_access_targets target
JOIN control_plane.artifacts artifact ON artifact.id=target.id AND artifact.organization_id=target.organization_id
-- Старый снимок события не сохраняет доступ к связанному запуску.
LEFT JOIN control_plane.runs r ON @include_actions::boolean AND r.id=artifact.run_id AND r.organization_id=artifact.organization_id
  AND EXISTS (
      SELECT FROM control_plane.catalog_access_targets run_target
      WHERE run_target.organization_id=artifact.organization_id AND run_target.kind='RUN' AND run_target.id=r.id
        AND control_plane.catalog_resource_visible(artifact.organization_id,@actor_id::uuid,'run.view','RUN',
            run_target.id,run_target.project_id,run_target.owner_id,run_target.related_ids,transaction_timestamp(),false))
LEFT JOIN control_plane.sessions s ON s.id=r.session_id AND s.organization_id=r.organization_id
LEFT JOIN control_plane.run_nodes n ON n.id=artifact.node_id AND n.run_id=r.id AND n.organization_id=r.organization_id
LEFT JOIN control_plane.vfs_result_files folder ON folder.artifact_id=artifact.id AND r.id IS NOT NULL
WHERE target.organization_id=@organization_id::uuid AND target.kind='ARTIFACT' AND target.ref=ANY(@artifact_refs::text[])
  AND (@authority_project='' OR target.project_id=NULLIF(@authority_project,'')::uuid)
  AND control_plane.catalog_resource_visible(@organization_id::uuid,@actor_id::uuid,'artifact.view',
      target.kind,target.id,target.project_id,target.owner_id,target.related_ids,transaction_timestamp());
