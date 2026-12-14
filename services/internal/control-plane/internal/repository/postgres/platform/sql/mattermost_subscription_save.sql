-- name: mattermost_subscription_save :one
INSERT INTO control_plane.mattermost_notification_subscriptions AS subscription
 (ref,organization_id,project_id,subject_id,approved_by,connection_id,
  connection_version,credential_revision_id,identity_id,identity_version,recipient_user_id,event_types,scope_digest,enabled)
VALUES (@ref,@organization_id::uuid,@project_id::uuid,NULLIF(@subject_id,'')::uuid,@actor_id::uuid,
 @connection_id::uuid,@connection_version,@credential_revision_id::uuid,NULLIF(@identity_id,'')::uuid,
 NULLIF(@identity_version::bigint,0),NULLIF(@recipient_user_id,''),@events::text[],@scope_digest,true)
ON CONFLICT (organization_id,project_id,subject_id) DO UPDATE SET
 approved_by=EXCLUDED.approved_by,connection_id=EXCLUDED.connection_id,
 connection_version=EXCLUDED.connection_version,credential_revision_id=EXCLUDED.credential_revision_id,
 identity_id=EXCLUDED.identity_id,identity_version=EXCLUDED.identity_version,recipient_user_id=EXCLUDED.recipient_user_id,
 event_types=EXCLUDED.event_types,scope_digest=EXCLUDED.scope_digest,enabled=true,
 bot_user_id=NULL,team_id=NULL,channel_id=NULL,version=subscription.version+1,updated_at=clock_timestamp()
 WHERE @expected_version::bigint=subscription.version
RETURNING id::text;
