-- name: mattermost_subscription_disable :exec
UPDATE control_plane.mattermost_notification_subscriptions SET
 enabled=false,bot_user_id=NULL,team_id=NULL,channel_id=NULL,version=version+1,updated_at=clock_timestamp()
WHERE id=$1::uuid AND version=$2::bigint;
