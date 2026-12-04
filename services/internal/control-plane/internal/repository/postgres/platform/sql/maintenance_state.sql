-- name: maintenance_state :one
SELECT enabled,version,changed_at
FROM control_plane.installation_maintenance
WHERE singleton;
