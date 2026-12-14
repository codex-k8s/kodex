-- name: telegram_list_deliveries :many
WITH visible AS NOT MATERIALIZED (
 SELECT delivery.ref,delivery.version,connection.ref AS connection_ref,run.ref AS run_ref,COALESCE(gate.ref,'') AS gate_ref,
  COALESCE(delivery.telegram_input->>'event_type','') AS event_type,delivery.state,delivery.attempt,
  delivery.state='FAILED' AND delivery.attempt<delivery.execution_max_attempts AND delivery.telegram_effect_started_at IS NULL AS retryable,
  delivery.safe_error_code,delivery.created_at,delivery.available_at,delivery.completed_at,
  CASE WHEN delivery.telegram_receipt IS NOT NULL THEN delivery.ref ELSE '' END AS receipt_ref
 FROM control_plane.interaction_deliveries delivery
 JOIN control_plane.runs run ON run.id=delivery.root_run_id AND run.organization_id=delivery.organization_id
 JOIN control_plane.integration_connections connection ON connection.id=delivery.connection_id AND connection.organization_id=delivery.organization_id
 LEFT JOIN control_plane.telegram_subscriptions subscription ON subscription.id=delivery.telegram_subscription_id
  AND subscription.organization_id=delivery.organization_id AND subscription.project_id=delivery.project_id
 LEFT JOIN control_plane.owner_gates gate ON gate.id=COALESCE(delivery.telegram_gate_id,delivery.gate_id)
 WHERE delivery.organization_id=@organization_id::uuid AND delivery.project_id=@project_id::uuid
  AND delivery.mattermost_subscription_id IS NULL
  AND (delivery.telegram_subscription_id IS NULL OR subscription.id IS NOT NULL)
  AND CASE WHEN @personal::boolean THEN subscription.personal_subject_id=@actor_id::uuid AND run.initiated_by=@actor_id::uuid
           ELSE subscription.personal_subject_id IS NULL END
  AND CASE WHEN connection.personal_telegram THEN @personal::boolean AND EXISTS (
   SELECT 1 FROM control_plane.telegram_personal_destinations destination
   WHERE destination.organization_id=delivery.organization_id AND destination.connection_id=connection.id
    AND destination.project_id=delivery.project_id AND destination.subject_id=@actor_id::uuid)
  ELSE control_plane.catalog_resource_visible(connection.organization_id,@actor_id::uuid,'integration.manage','INTEGRATION',
   connection.id,NULL,connection.created_by,'{}'::jsonb,transaction_timestamp()) END
  AND EXISTS (SELECT 1 FROM control_plane.catalog_access_targets target
   WHERE target.organization_id=run.organization_id AND target.kind='RUN' AND target.id=run.id
    AND control_plane.catalog_resource_visible(run.organization_id,@actor_id::uuid,'run.view',target.kind,
     target.id,target.project_id,target.owner_id,target.related_ids,transaction_timestamp()))
)
SELECT * FROM visible v
WHERE @after='' OR (v.created_at,v.ref)<(SELECT anchor.created_at,anchor.ref FROM visible anchor WHERE anchor.ref=@after)
ORDER BY v.created_at DESC,v.ref DESC LIMIT @limit;
