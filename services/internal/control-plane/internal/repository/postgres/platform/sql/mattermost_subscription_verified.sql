-- name: mattermost_subscription_verified :exec
UPDATE control_plane.mattermost_notification_subscriptions
SET bot_user_id=$3,team_id=$4,channel_id=$5,updated_at=clock_timestamp()
WHERE id=$1::uuid AND version=$2::bigint AND enabled
  AND control_plane.mattermost_notification_current(id);
