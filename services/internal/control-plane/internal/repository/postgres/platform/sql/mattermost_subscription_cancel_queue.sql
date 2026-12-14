-- name: mattermost_subscription_cancel_queue :exec
UPDATE control_plane.interaction_deliveries
SET state=CASE WHEN mattermost_effect_started_at IS NULL THEN 'CANCELLED' ELSE 'UNKNOWN_OUTCOME' END,
    safe_error_code=CASE WHEN mattermost_effect_started_at IS NULL THEN 'INTERACTION_CONFIGURATION_INVALID' ELSE 'INTERACTION_OUTCOME_UNKNOWN' END,
    lease_ref=NULL,fence_digest=NULL,lease_expires_at=NULL,workload_instance=NULL,version=version+1,
    completed_at=clock_timestamp(),updated_at=clock_timestamp()
WHERE mattermost_subscription_id=$1::uuid AND state IN ('DUE','CLAIMED','FAILED') AND completed_at IS NULL;
