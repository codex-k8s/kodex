-- name: mattermost_notification_history :many
WITH visible AS NOT MATERIALIZED (
 SELECT delivery.ref,delivery.version,connection.ref AS connection_ref,COALESCE(run.ref,'') AS run_ref,
  COALESCE(delivery.mattermost_snapshot->>'gateRef','') AS gate_ref,delivery.mattermost_event_type,delivery.state,delivery.attempt,
  delivery.state='FAILED' AND delivery.attempt<delivery.execution_max_attempts
   AND delivery.completed_at IS NULL
   AND delivery.mattermost_effect_started_at IS NULL AND delivery.mattermost_expires_at>statement_timestamp() AS retryable,
  delivery.safe_error_code,delivery.created_at,delivery.available_at,delivery.completed_at,
  CASE WHEN delivery.external_post_ref IS NOT NULL AND delivery.state='SUCCEEDED' THEN delivery.ref ELSE '' END AS receipt_ref
 FROM control_plane.interaction_deliveries delivery
 JOIN control_plane.mattermost_notification_subscriptions subscription ON subscription.id=delivery.mattermost_subscription_id
  AND subscription.organization_id=delivery.organization_id AND subscription.project_id=delivery.project_id
 JOIN control_plane.integration_connections connection ON connection.id=delivery.connection_id AND connection.organization_id=delivery.organization_id
 LEFT JOIN control_plane.runs run ON run.id=delivery.root_run_id AND run.organization_id=delivery.organization_id AND run.project_id=delivery.project_id
 WHERE delivery.organization_id=@organization_id::uuid AND delivery.project_id=@project_id::uuid
   AND CASE WHEN @personal::boolean THEN subscription.subject_id=@actor_id::uuid ELSE subscription.subject_id IS NULL END
   AND control_plane.catalog_resource_visible(connection.organization_id,@actor_id::uuid,
       CASE WHEN @personal::boolean THEN 'integration.view' ELSE 'integration.manage' END,
       'INTEGRATION',connection.id,NULL,connection.created_by,'{}'::jsonb,statement_timestamp())
   AND (delivery.mattermost_event_type='TEST' OR EXISTS (
      SELECT 1 FROM control_plane.catalog_access_targets run_target
      WHERE run_target.organization_id=delivery.organization_id AND run_target.kind='RUN' AND run_target.id=run.id
        AND control_plane.catalog_resource_visible(run.organization_id,@actor_id::uuid,'run.view',run_target.kind,
          run_target.id,run_target.project_id,run_target.owner_id,run_target.related_ids,statement_timestamp())))
)
SELECT * FROM visible v
WHERE @after='' OR (v.created_at,v.ref)<(SELECT anchor.created_at,anchor.ref FROM visible anchor WHERE anchor.ref=@after)
ORDER BY v.created_at DESC,v.ref DESC LIMIT @limit;
