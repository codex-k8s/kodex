-- name: automation_source_result :one
SELECT input,coalesce(result_summary,''),coalesce(safe_error_code,'')
FROM control_plane.runs WHERE organization_id=$1::uuid AND project_id=$2::uuid AND id=$3::uuid AND version=$4
