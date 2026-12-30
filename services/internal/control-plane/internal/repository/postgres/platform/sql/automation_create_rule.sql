-- name: automation_create_rule :exec
INSERT INTO control_plane.automation_rules(organization_id,project_id,ref,name,state,draft,created_by)
 VALUES ($1::uuid,$2::uuid,$3,$4,'DRAFT',$5::jsonb,$6::uuid)
