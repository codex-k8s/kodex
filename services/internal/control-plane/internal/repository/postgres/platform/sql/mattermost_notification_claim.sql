-- name: mattermost_notification_claim :many
WITH settling AS (
 SELECT delivery.id
 FROM control_plane.interaction_deliveries delivery
 WHERE delivery.organization_id=@organization_id::uuid AND delivery.capability_key='mattermost.subscription_notifications'
  AND delivery.state IN ('DUE','FAILED','CLAIMED')
  AND delivery.completed_at IS NULL
  AND (delivery.mattermost_expires_at<=clock_timestamp()
       OR (delivery.state='CLAIMED' AND delivery.lease_expires_at<=clock_timestamp())
       OR NOT control_plane.mattermost_notification_delivery_current(delivery.id))
 ORDER BY delivery.updated_at LIMIT 50 FOR UPDATE SKIP LOCKED
), settled AS (
 UPDATE control_plane.interaction_deliveries delivery
 SET state=CASE WHEN delivery.mattermost_effect_started_at IS NOT NULL THEN 'UNKNOWN_OUTCOME'
                WHEN delivery.mattermost_expires_at<=clock_timestamp()
                     OR NOT control_plane.mattermost_notification_delivery_current(delivery.id)
                     OR delivery.attempt>=delivery.execution_max_attempts THEN 'CANCELLED'
                ELSE 'DUE' END,
     safe_error_code=CASE WHEN delivery.mattermost_effect_started_at IS NOT NULL THEN 'INTERACTION_OUTCOME_UNKNOWN'
                          ELSE 'INTERACTION_LEASE_EXPIRED' END,
     completed_at=CASE WHEN delivery.mattermost_effect_started_at IS NOT NULL
                           OR delivery.mattermost_expires_at<=clock_timestamp()
                           OR NOT control_plane.mattermost_notification_delivery_current(delivery.id)
                           OR delivery.attempt>=delivery.execution_max_attempts THEN clock_timestamp() END,
     lease_ref=NULL,fence_digest=NULL,lease_expires_at=NULL,workload_instance=NULL,
     version=delivery.version+1,updated_at=clock_timestamp()
 FROM settling WHERE settling.id=delivery.id
 RETURNING delivery.id
), candidates AS (
 SELECT delivery.id, gen_random_uuid()::text AS fence
 FROM control_plane.interaction_deliveries delivery
 WHERE delivery.organization_id=@organization_id::uuid AND delivery.capability_key='mattermost.subscription_notifications'
   AND delivery.state IN ('DUE','FAILED') AND delivery.available_at<=clock_timestamp()
   AND delivery.completed_at IS NULL
   AND delivery.attempt<delivery.execution_max_attempts AND delivery.mattermost_expires_at>clock_timestamp()
   AND delivery.mattermost_effect_started_at IS NULL
   AND control_plane.mattermost_notification_delivery_current(delivery.id)
   AND NOT EXISTS (SELECT 1 FROM settled WHERE settled.id=delivery.id)
 ORDER BY delivery.available_at,delivery.created_at LIMIT @limit FOR UPDATE SKIP LOCKED
), claimed AS (
 UPDATE control_plane.interaction_deliveries delivery
 SET state='CLAIMED',attempt=delivery.attempt+1,generation=delivery.generation+1,
     lease_ref='idl_'||replace(gen_random_uuid()::text,'-',''),fence_digest=encode(digest(candidate.fence,'sha256'),'hex'),
     workload_instance=@instance,lease_expires_at=LEAST(delivery.mattermost_expires_at,clock_timestamp()+interval '45 seconds'),
     safe_error_code='',version=delivery.version+1,updated_at=clock_timestamp()
 FROM candidates candidate WHERE candidate.id=delivery.id
 RETURNING delivery.*,candidate.fence
)
SELECT claimed.ref,connection.ref,connection.version,connection.public_configuration->>'base_url',
       connection.public_configuration->>'team_name',connection.public_configuration->>'channel_name',project.language,
       claimed.lease_ref,claimed.fence,claimed.generation,claimed.lease_expires_at,claimed.mattermost_snapshot,claimed.mattermost_input_digest,
       credential.ref,credential.revision,credential.secret_ref,credential.secret_uid::text,credential.secret_resource_version,
       credential.content_sha256,credential.created_at
FROM claimed
JOIN control_plane.mattermost_notification_subscriptions subscription ON subscription.id=claimed.mattermost_subscription_id
  AND subscription.organization_id=claimed.organization_id
JOIN control_plane.integration_connections connection ON connection.id=claimed.connection_id AND connection.organization_id=claimed.organization_id
JOIN control_plane.integration_credential_revisions credential ON credential.id=subscription.credential_revision_id
  AND credential.connection_id=connection.id AND credential.organization_id=connection.organization_id
JOIN control_plane.projects project ON project.id=claimed.project_id AND project.organization_id=claimed.organization_id
ORDER BY claimed.created_at;
