-- name: telegram_retry_notifications :one
SELECT old_root.notification_channels,old_root.notification_personal_explicit
FROM control_plane.runs old_root
WHERE old_root.id=$1::uuid AND old_root.organization_id=$2::uuid AND old_root.root_run_id=old_root.id;
