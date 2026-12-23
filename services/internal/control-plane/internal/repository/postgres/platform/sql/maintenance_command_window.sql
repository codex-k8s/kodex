-- name: maintenance_command_window :one
SELECT enabled, version FROM control_plane.installation_maintenance
WHERE singleton FOR SHARE;
