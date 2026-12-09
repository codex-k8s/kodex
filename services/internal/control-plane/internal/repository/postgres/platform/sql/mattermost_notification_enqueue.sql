-- name: mattermost_notification_enqueue :exec
INSERT INTO control_plane.interaction_deliveries(
 ref,organization_id,project_id,connection_id,root_run_id,capability_key,message_key,template_data,state,
 execution_max_attempts,mattermost_subscription_id,mattermost_subscription_version,mattermost_source_key,
 mattermost_event_type,mattermost_snapshot,mattermost_input_digest,mattermost_expires_at)
SELECT @ref,subscription.organization_id,subscription.project_id,subscription.connection_id,NULLIF(@run_id,'')::uuid,
 'mattermost.subscription_notifications','MATTERMOST_SUBSCRIPTION_NOTIFICATION','{}','DUE',3,subscription.id,
 subscription.version,@source_key,@event,@snapshot::jsonb,@input_digest,@expires_at
FROM control_plane.mattermost_notification_subscriptions subscription
WHERE subscription.id=@subscription_id::uuid AND subscription.version=@version
 AND control_plane.mattermost_notification_current(subscription.id)
ON CONFLICT (mattermost_subscription_id,mattermost_source_key) WHERE mattermost_subscription_id IS NOT NULL DO NOTHING;
