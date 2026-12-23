-- name: installation_backup_status :one
SELECT version, target_sha256, step, offered_until, updated_at, operation_kind,
       nullif(problem,''), archive_sha256, archive_bytes, rehearsal_until
FROM control_plane.installation_backup WHERE organization_id=$1::uuid;
