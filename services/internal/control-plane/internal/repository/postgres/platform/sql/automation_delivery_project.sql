-- name: automation_delivery_project :one
SELECT p.id::text,p.ref FROM control_plane.automation_actions a JOIN control_plane.projects p ON p.id=a.project_id
WHERE a.organization_id=$1::uuid AND a.ref=$2 AND a.target_type='WEBHOOK'
