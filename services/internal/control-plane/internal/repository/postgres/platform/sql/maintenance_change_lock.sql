-- name: maintenance_change_lock :one
SELECT singleton
FROM control_plane.installation_maintenance
WHERE singleton
FOR UPDATE;
