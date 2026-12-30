-- name: automation_lock_rule :one
SELECT id::text FROM control_plane.automation_rules
WHERE organization_id=$1::uuid AND project_id=$2::uuid AND ref=$3 FOR UPDATE
