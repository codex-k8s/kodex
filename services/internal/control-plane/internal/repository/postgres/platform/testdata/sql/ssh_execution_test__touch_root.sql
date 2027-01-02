-- name: ssh_execution_test__touch_root :exec
UPDATE control_plane.runs
SET updated_at = updated_at
WHERE organization_id = $1::uuid AND ref = $2;
