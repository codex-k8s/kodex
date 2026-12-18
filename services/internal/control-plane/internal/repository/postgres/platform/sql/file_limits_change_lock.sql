-- name: file_limits_change_lock :one
SELECT file_size_limit_mib, delivery_size_limit_mib, version
FROM control_plane.installation_file_limits
WHERE singleton
FOR UPDATE;
