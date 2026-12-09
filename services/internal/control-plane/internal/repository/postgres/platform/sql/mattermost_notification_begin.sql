-- name: mattermost_notification_begin :exec
UPDATE control_plane.interaction_deliveries
SET mattermost_effect_started_at=clock_timestamp(),mattermost_effect_target=$2::jsonb,
    version=version+1,updated_at=clock_timestamp()
WHERE id=$1::uuid AND mattermost_effect_started_at IS NULL AND state='CLAIMED'
  AND lease_expires_at>clock_timestamp()
  AND control_plane.mattermost_notification_delivery_current(id);
