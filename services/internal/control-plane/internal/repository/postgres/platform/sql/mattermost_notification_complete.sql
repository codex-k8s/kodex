-- name: mattermost_notification_complete :exec
UPDATE control_plane.interaction_deliveries
SET state=@state, safe_error_code=@safe_error_code,
    external_team_ref=NULLIF(@team_id,''),external_channel_ref=NULLIF(@channel_id,''),external_post_ref=NULLIF(@post_id,''),
    lease_ref=NULL,fence_digest=NULL,lease_expires_at=NULL,workload_instance=NULL,
    mattermost_effect_started_at=CASE WHEN @retry::boolean THEN NULL ELSE mattermost_effect_started_at END,
    mattermost_effect_target=CASE WHEN @retry::boolean THEN NULL ELSE mattermost_effect_target END,
    available_at=CASE WHEN @retry::boolean THEN clock_timestamp()+make_interval(secs=>@retry_seconds::integer) ELSE available_at END,
    completed_at=CASE WHEN @retry::boolean THEN NULL ELSE clock_timestamp() END,
    version=version+1,updated_at=clock_timestamp()
WHERE id=@id::uuid AND state='CLAIMED';
