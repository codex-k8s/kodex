-- name: work_message_attachment_files :many
SELECT item.artifact_ref, item.file_name, item.media_type, item.digest, item.size_bytes,
       content.object_key, COALESCE(content.object_version, ''), COALESCE(content.object_etag, ''),
       recipient.file_size_limit_mib, item.artifact_revision, item.artifact_version, project.ref,
       artifact.scan_state, artifact.preview_state, artifact.source, artifact.created_at
FROM control_plane.attachment_sets attachment_set
JOIN control_plane.projects project ON project.organization_id=attachment_set.organization_id
  AND project.id=attachment_set.project_id
JOIN control_plane.agents recipient ON recipient.id=@agent_id::uuid
  AND recipient.organization_id=attachment_set.organization_id AND recipient.project_id=attachment_set.project_id
JOIN control_plane.attachment_set_items item ON item.attachment_set_id=attachment_set.id
JOIN control_plane.artifact_history artifact
  ON artifact.id=item.artifact_id AND artifact.organization_id=attachment_set.organization_id
  AND artifact.project_id=attachment_set.project_id AND artifact.ref=item.artifact_ref
  AND artifact.revision=item.artifact_revision AND artifact.file_name=item.file_name AND artifact.media_type=item.media_type
  AND artifact.digest=item.digest AND artifact.size_bytes=item.size_bytes AND artifact.source=item.source
JOIN control_plane.artifact_revision_content content ON content.revision_id=artifact.revision_id
  AND content.digest=item.digest AND content.size_bytes=item.size_bytes
JOIN control_plane.artifact_heads head ON head.id=artifact.id
JOIN control_plane.catalog_access_targets target ON target.id=artifact.id AND target.organization_id=artifact.organization_id
  AND target.kind='ARTIFACT'
WHERE attachment_set.organization_id=@organization_id::uuid AND attachment_set.project_id=@project_id::uuid
  AND attachment_set.id=@attachment_set_id::uuid AND attachment_set.state='FINALIZED' AND attachment_set.purpose='SESSION_TURN'
  AND attachment_set.created_by=@actor_id::uuid
  AND artifact.lifecycle_state='ACTIVE' AND artifact.scan_state IN ('CLEAN','NOT_SCANNED')
  AND control_plane.catalog_resource_visible(attachment_set.organization_id,attachment_set.created_by,'artifact.view',
      target.kind,target.id,target.project_id,target.owner_id,target.related_ids,statement_timestamp(),false)
  AND control_plane.catalog_resource_visible(attachment_set.organization_id,attachment_set.created_by,'artifact.download',
      target.kind,target.id,target.project_id,target.owner_id,target.related_ids,statement_timestamp(),false)
  AND control_plane.private_file_origin_allowed(attachment_set.organization_id,attachment_set.created_by,artifact.id)
  AND control_plane.catalog_resource_visible(attachment_set.organization_id,attachment_set.created_by,'artifact.bind',
      target.kind,target.id,target.project_id,target.owner_id,target.related_ids,statement_timestamp(),false)
  AND control_plane.runtime_vfs_file_visible(@agent_id::uuid,artifact.id,artifact.revision_id)
ORDER BY item.position
FOR SHARE OF head
