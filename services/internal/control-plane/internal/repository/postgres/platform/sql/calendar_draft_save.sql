-- name: calendar_draft_save :exec
UPDATE control_plane.schedules
SET draft=$4::jsonb,version=version+1,updated_at=clock_timestamp()
WHERE organization_id=$1::uuid AND id=$2::uuid AND version=$3 AND lifecycle_state='ACTIVE'
