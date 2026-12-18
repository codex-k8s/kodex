-- name: file_limits_update :one
UPDATE control_plane.installation_file_limits
SET file_size_limit_mib = $2::integer,
    delivery_size_limit_mib = $3::integer,
    version = version + 1,
    changed_at = clock_timestamp()
WHERE singleton AND version = $1::bigint
RETURNING file_size_limit_mib, delivery_size_limit_mib, version;
