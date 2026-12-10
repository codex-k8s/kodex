-- name: mattermost_notification_lease :one
SELECT delivery.id::text,delivery.mattermost_subscription_id::text,delivery.mattermost_subscription_version,
       delivery.mattermost_snapshot,delivery.mattermost_input_digest,delivery.mattermost_effect_started_at,
       delivery.mattermost_effect_target,delivery.attempt,delivery.execution_max_attempts,
       control_plane.mattermost_notification_delivery_current(delivery.id)
FROM control_plane.interaction_deliveries delivery
JOIN control_plane.mattermost_notification_subscriptions subscription ON subscription.id=delivery.mattermost_subscription_id
  AND subscription.organization_id=delivery.organization_id
JOIN control_plane.integration_connections connection ON connection.id=delivery.connection_id AND connection.organization_id=delivery.organization_id
WHERE delivery.organization_id=@organization_id::uuid AND delivery.capability_key='mattermost.subscription_notifications'
  AND delivery.ref=@delivery_ref AND delivery.lease_ref=@lease_ref AND delivery.generation=@generation
  AND delivery.fence_digest=encode(digest(@fence,'sha256'),'hex') AND delivery.state='CLAIMED'
  AND delivery.lease_expires_at>clock_timestamp()
FOR UPDATE OF subscription,delivery,connection;
