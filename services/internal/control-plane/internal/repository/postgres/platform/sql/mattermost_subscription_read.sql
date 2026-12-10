-- name: mattermost_subscription_read :one
SELECT subscription.id::text, subscription.ref, connection.ref, subscription.version, subscription.event_types,
       subscription.enabled, subscription.updated_at, COALESCE(subscription.recipient_user_id,''),
       subscription.scope_digest, COALESCE(subscription.bot_user_id,''), COALESCE(subscription.team_id,''),
       COALESCE(subscription.channel_id,''), COALESCE(identity.external_team_ref,''), COALESCE(identity.external_channel_ref,''),
       CASE WHEN NOT subscription.enabled THEN 'DISABLED'
            WHEN NOT control_plane.mattermost_notification_current(subscription.id) THEN 'CHECK_REQUIRED'
            WHEN EXISTS (SELECT 1 FROM control_plane.interaction_deliveries delivery
                WHERE delivery.mattermost_subscription_id=subscription.id
                  AND delivery.mattermost_subscription_version=subscription.version
                  AND delivery.mattermost_event_type='TEST' AND delivery.completed_at IS NULL
                  AND delivery.state IN ('DUE','CLAIMED','FAILED')) THEN 'CHECKING'
            WHEN subscription.channel_id IS NOT NULL THEN 'ACTIVE'
            WHEN EXISTS (SELECT 1 FROM control_plane.interaction_deliveries delivery
                WHERE delivery.mattermost_subscription_id=subscription.id
                  AND delivery.mattermost_subscription_version=subscription.version
                  AND delivery.mattermost_event_type='TEST' AND delivery.state IN ('FAILED','UNKNOWN_OUTCOME')) THEN 'CHECK_FAILED'
            ELSE 'CHECK_REQUIRED' END
FROM control_plane.mattermost_notification_subscriptions subscription
JOIN control_plane.integration_connections connection ON connection.id=subscription.connection_id
  AND connection.organization_id=subscription.organization_id
LEFT JOIN control_plane.interaction_identities identity ON identity.id=subscription.identity_id
  AND identity.organization_id=subscription.organization_id
WHERE subscription.organization_id=@organization_id::uuid AND subscription.project_id=@project_id::uuid
  AND subscription.subject_id IS NOT DISTINCT FROM NULLIF(@subject_id,'')::uuid;
