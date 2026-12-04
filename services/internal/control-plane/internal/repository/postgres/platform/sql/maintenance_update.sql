-- name: maintenance_update :one
UPDATE control_plane.installation_maintenance
SET enabled=$2::boolean,
    version=version+CASE WHEN enabled IS DISTINCT FROM $2::boolean THEN 1 ELSE 0 END,
    changed_at=CASE WHEN enabled IS DISTINCT FROM $2::boolean THEN clock_timestamp() ELSE changed_at END
WHERE singleton AND version=$1::bigint
RETURNING enabled,version,changed_at;
