-- name: git_package_audit :one
SELECT count(*)
FROM control_plane.audit_events
WHERE resource_ref = $1 AND action = $2;
