-- name: chat_room_files :one
SELECT COALESCE(array_agg(i.artifact_ref ORDER BY i.position),ARRAY[]::text[]), count(*) FILTER(WHERE i.media_type LIKE 'image/%')
FROM control_plane.attachment_sets s
JOIN control_plane.attachment_set_items i ON i.attachment_set_id=s.id
JOIN control_plane.artifact_heads h ON h.id=i.artifact_id AND h.organization_id=s.organization_id
   AND h.project_id=s.project_id AND h.created_by=s.created_by AND h.run_id IS NULL
JOIN control_plane.artifact_revisions rev ON rev.artifact_id=h.id AND rev.id=h.current_revision_id AND rev.revision=i.artifact_revision
WHERE s.id=$1::uuid AND s.created_by=$2::uuid AND s.organization_id=$3::uuid AND s.project_id=$4::uuid
 AND NOT EXISTS (SELECT FROM control_plane.artifact_revisions other WHERE other.artifact_id=h.id AND other.id<>rev.id)
