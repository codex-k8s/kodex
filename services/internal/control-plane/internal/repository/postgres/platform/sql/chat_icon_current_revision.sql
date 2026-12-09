-- name: chat_icon_current_revision :one
SELECT revision.id::text
FROM control_plane.artifact_heads head
JOIN control_plane.artifact_revisions revision ON revision.artifact_id=head.id AND revision.id=head.current_revision_id
WHERE head.organization_id=$1::uuid AND head.project_id=$2::uuid AND head.ref=$3
  AND head.lifecycle_state='ACTIVE'
  AND revision.scan_state='CLEAN' AND revision.preview_state='AVAILABLE'
  AND revision.media_type IN ('image/jpeg','image/png','image/webp')
  AND revision.size_bytes BETWEEN 1 AND 5242880
FOR SHARE OF head;
