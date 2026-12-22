-- name: maintenance_channel_lock :one
SELECT enabled, version FROM control_plane.installation_maintenance
WHERE singleton AND pg_try_advisory_xact_lock(hashtextextended('kodex.control-maintenance.channel', 0))
FOR SHARE SKIP LOCKED;
