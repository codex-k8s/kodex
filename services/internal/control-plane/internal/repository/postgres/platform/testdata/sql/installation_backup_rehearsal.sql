-- name: installation_backup_rehearsal :one
UPDATE control_plane.installation_backup
SET step='SUCCEEDED', archive_sha256=repeat('d',64), archive_bytes=12345,
    version=version+1, rehearsal_until=clock_timestamp()+interval '1 minute'
WHERE operation_kind='CREATE_AND_TEST' AND step='REQUESTED'
RETURNING version;
