-- name: chat_icon_set_project :one
UPDATE control_plane.projects
SET icon_revision_id=NULLIF($4,'')::uuid, version=version+1, updated_at=clock_timestamp()
WHERE organization_id=$1::uuid AND ref=$2 AND version=$3 AND lifecycle='ACTIVE'
RETURNING id::text,ref,name,purpose,language,lifecycle,version,created_at,updated_at;
