-- name: automation_create_receiver :exec
INSERT INTO control_plane.automation_receivers(organization_id,project_id,ref,name,origin,path,auth_scheme,
 enabled,idempotent,signing_key,bearer_key,created_by)
VALUES ($1::uuid,$2::uuid,$3,$4,$5,$6,$7,true,$8,$9::jsonb,$10::jsonb,$11::uuid)
