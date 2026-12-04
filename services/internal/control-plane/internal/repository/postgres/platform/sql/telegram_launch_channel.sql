-- name: telegram_launch_channel :one
SELECT COALESCE(max(subscription.ref) FILTER (WHERE subscription.personal_subject_id IS NULL),''),
 COALESCE(max(subscription.scope_digest) FILTER (WHERE subscription.personal_subject_id IS NULL),''),
 COALESCE(max(subscription.ref) FILTER (WHERE subscription.personal_subject_id=@actor_id::uuid),''),
 COALESCE(max(subscription.scope_digest) FILTER (WHERE subscription.personal_subject_id=@actor_id::uuid),'')
FROM control_plane.projects project
LEFT JOIN control_plane.telegram_subscriptions subscription
 ON subscription.organization_id=project.organization_id AND subscription.project_id=project.id
 AND (subscription.personal_subject_id IS NULL OR subscription.personal_subject_id=@actor_id::uuid)
 AND subscription.enabled
 AND (subscription.expires_at IS NULL OR subscription.expires_at>clock_timestamp())
 AND (subscription.max_effects IS NULL OR subscription.used_effects<subscription.max_effects)
 AND control_plane.telegram_subscription_current(subscription.id)
WHERE project.organization_id=@organization_id::uuid AND project.ref=@project_ref AND project.lifecycle='ACTIVE'
 AND (NULLIF(@authority_project,'')::uuid IS NULL OR project.id=NULLIF(@authority_project,'')::uuid)
 AND control_plane.catalog_resource_visible(project.organization_id,@actor_id::uuid,'project.view','PROJECT',
     project.id,project.id,project.created_by,'{}'::jsonb,transaction_timestamp())
GROUP BY project.id;
