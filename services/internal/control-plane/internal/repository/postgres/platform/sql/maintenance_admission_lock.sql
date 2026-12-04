-- name: maintenance_admission_lock :one
SELECT enabled
FROM control_plane.installation_maintenance
WHERE singleton
FOR SHARE;
