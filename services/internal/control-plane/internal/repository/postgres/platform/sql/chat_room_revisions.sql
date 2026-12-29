-- name: chat_room_revisions :many
SELECT h.ref, rev.ref
FROM control_plane.artifact_heads h
JOIN control_plane.artifact_revisions rev ON rev.artifact_id=h.id AND rev.id=h.current_revision_id
WHERE h.organization_id=$1::uuid AND h.project_id=$2::uuid AND h.ref=ANY($3::text[])
  AND h.lifecycle_state='ACTIVE'
