-- name: artifact_effective_references :many
SELECT artifact.ref, artifact.version, artifact.lifecycle_state, artifact.scan_state, ARRAY(
    SELECT permission FROM unnest(ARRAY['artifact.download','artifact.bind','artifact.delete','artifact.restore','artifact.purge']) permission
    WHERE @include_actions::boolean
      AND (permission='artifact.download' OR control_plane.private_file_origin_allowed(@organization_id::uuid,@actor_id::uuid,artifact.id))
      AND control_plane.catalog_resource_visible(@organization_id::uuid,@actor_id::uuid,permission,
        target.kind,target.id,target.project_id,target.owner_id,target.related_ids,transaction_timestamp())
), COALESCE((
    SELECT folder.folder_path
    FROM control_plane.vfs_result_files folder
    JOIN control_plane.catalog_access_targets run_target
      ON run_target.organization_id=artifact.organization_id AND run_target.kind='RUN'
     AND run_target.id=artifact.run_id
    WHERE @include_actions::boolean AND folder.artifact_id=artifact.id
      AND control_plane.catalog_resource_visible(artifact.organization_id,@actor_id::uuid,'run.view',
          'RUN',run_target.id,run_target.project_id,run_target.owner_id,run_target.related_ids,
          transaction_timestamp(),false)
), '')
FROM control_plane.catalog_access_targets target
JOIN control_plane.artifacts artifact ON artifact.id=target.id AND artifact.organization_id=target.organization_id
WHERE target.organization_id=@organization_id::uuid AND target.kind='ARTIFACT' AND target.ref=ANY(@artifact_refs::text[])
  AND (@authority_project='' OR target.project_id=NULLIF(@authority_project,'')::uuid)
  AND control_plane.catalog_resource_visible(@organization_id::uuid,@actor_id::uuid,'artifact.view',
      target.kind,target.id,target.project_id,target.owner_id,target.related_ids,transaction_timestamp());
