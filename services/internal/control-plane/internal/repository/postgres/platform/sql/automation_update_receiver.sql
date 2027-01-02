-- name: automation_update_receiver :exec
UPDATE control_plane.automation_receivers SET name=$4,origin=$5,path=$6,auth_scheme=$7,idempotent=$8,
 signing_key=$9::jsonb,bearer_key=$10::jsonb,version=version+1,updated_at=clock_timestamp()
WHERE organization_id=$1::uuid AND project_id=$2::uuid AND ref=$3 AND version=$11
