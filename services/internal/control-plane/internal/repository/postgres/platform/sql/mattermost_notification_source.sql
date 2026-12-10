-- name: mattermost_notification_source :many
SELECT subscription.id::text, subscription.ref, subscription.version, subscription.scope_digest,
       project.ref, COALESCE(subscription.recipient_user_id,''), subscription.bot_user_id,
       subscription.team_id, subscription.channel_id, COALESCE(identity.external_team_ref,''),
       COALESCE(identity.external_channel_ref,''), run.ref, COALESCE(gate.ref,''), source.event_type
FROM control_plane.mattermost_notification_subscriptions subscription
JOIN control_plane.projects project ON project.id=subscription.project_id AND project.organization_id=subscription.organization_id
JOIN control_plane.runs run ON run.id=@run_id::uuid AND run.id=run.root_run_id
  AND run.organization_id=subscription.organization_id AND run.project_id=project.id
LEFT JOIN control_plane.interaction_identities identity ON identity.id=subscription.identity_id
  AND identity.organization_id=subscription.organization_id
LEFT JOIN control_plane.owner_gates gate ON gate.id=NULLIF(@gate_id,'')::uuid
  AND gate.organization_id=subscription.organization_id AND gate.root_run_id=run.id AND gate.project_id=project.id
JOIN control_plane.catalog_access_targets target ON target.id=run.id AND target.organization_id=run.organization_id AND target.kind='RUN'
CROSS JOIN LATERAL (
 SELECT CASE WHEN gate.id IS NOT NULL AND gate.state='OPEN' THEN 'HUMAN_GATE'
             WHEN @gate_id='' AND run.state='SUCCEEDED' THEN 'FINISHED'
             WHEN @gate_id='' AND run.state='FAILED' THEN 'FAILED' END AS event_type
) source
WHERE subscription.organization_id=@organization_id::uuid AND subscription.project_id=@project_id::uuid
  AND subscription.channel_id IS NOT NULL AND control_plane.mattermost_notification_current(subscription.id)
  AND source.event_type=ANY(subscription.event_types)
  AND (subscription.subject_id IS NULL OR subscription.subject_id=run.initiated_by)
  AND control_plane.catalog_resource_visible(run.organization_id,subscription.approved_by,'run.view',
      target.kind,target.id,target.project_id,target.owner_id,target.related_ids,statement_timestamp())
  AND (run.notification_channels IS NULL OR run.notification_channels @>
    jsonb_build_array(jsonb_build_object('ref',subscription.ref,'scopeDigest',subscription.scope_digest)))
  AND (SELECT count(*) FROM control_plane.interaction_deliveries pending
       WHERE pending.mattermost_subscription_id=subscription.id
         AND pending.state IN ('DUE','CLAIMED','FAILED')
         AND pending.completed_at IS NULL
         AND pending.mattermost_expires_at>statement_timestamp()) < 50
ORDER BY subscription.id FOR UPDATE OF subscription;
