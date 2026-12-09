-- name: chat_icon_set_workflow :exec
UPDATE control_plane.workflows
SET icon_revision_id=NULLIF($5,'')::uuid, version=version+1, updated_at=clock_timestamp()
WHERE organization_id=$1::uuid AND project_id=$2::uuid AND ref=$3 AND version=$4 AND state<>'ARCHIVED'
  AND EXISTS (SELECT 1 FROM control_plane.projects WHERE id=$2::uuid AND organization_id=$1::uuid AND lifecycle='ACTIVE');
