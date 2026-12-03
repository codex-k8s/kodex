-- name: telegram_source_candidate :many
SELECT subscription.id::text,subscription.ref,subscription.version,subscription.scope_digest,subscription.configuration,
 subscription.expires_at,subscription.connection_version,subscription.definition_digest,credential.ref,
 run.ref,run.version,project.ref,
 COALESCE(gate.ref,''),COALESCE(gate.version,0),clock_timestamp(),source.event_type,
 (SELECT count(*) FROM control_plane.interaction_deliveries pending
  WHERE pending.telegram_subscription_id=subscription.id AND pending.state IN ('DUE','FAILED','CLAIMED'))
FROM control_plane.telegram_subscriptions subscription
JOIN control_plane.projects project ON project.id=subscription.project_id AND project.organization_id=subscription.organization_id
JOIN control_plane.integration_credential_revisions credential ON credential.id=subscription.credential_revision_id
 AND credential.organization_id=subscription.organization_id AND credential.connection_id=subscription.connection_id
JOIN control_plane.runs run ON run.id=@root_run_id::uuid AND run.organization_id=subscription.organization_id
 AND run.project_id=project.id AND run.id=run.root_run_id
LEFT JOIN control_plane.owner_gates gate ON gate.id=NULLIF(@gate_id,'')::uuid AND gate.organization_id=subscription.organization_id
 AND gate.root_run_id=run.id AND gate.project_id=project.id
CROSS JOIN LATERAL (SELECT CASE WHEN @gate_id<>'' THEN 'HUMAN_GATE' WHEN run.state='SUCCEEDED' THEN 'FINISHED' ELSE 'FAILED' END AS event_type) source
WHERE subscription.organization_id=@organization_id::uuid AND subscription.project_id=@project_id::uuid
 AND control_plane.telegram_subscription_eligible(subscription.id,run.id,NULLIF(@gate_id,'')::uuid,source.event_type)
ORDER BY subscription.id
FOR UPDATE OF subscription;
