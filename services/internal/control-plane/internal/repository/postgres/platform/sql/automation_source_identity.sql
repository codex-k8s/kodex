-- name: automation_source_identity :one
SELECT ref FROM control_plane.runs
WHERE organization_id=$1::uuid AND project_id=$2::uuid AND id=$3::uuid
 AND version=$4 AND state=$5 AND target_type=$6 AND target_ref=$7 AND automation_target_version=$8
 AND parent_run_id IS NULL AND root_run_id=id
