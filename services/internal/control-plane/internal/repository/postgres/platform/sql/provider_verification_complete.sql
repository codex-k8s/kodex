-- name: provider_verification_complete :exec
UPDATE control_plane.provider_account_verifications verification
SET state = CASE WHEN result.verified THEN 'VERIFIED' ELSE 'FAILED' END,
    safe_reason = CASE
        WHEN result.is_probe AND result.verified THEN 'MODEL_PROBE_VERIFIED'
        WHEN result.is_probe THEN 'MODEL_PROBE_FAILED'
        WHEN result.verified THEN 'CREDENTIAL_REACHABILITY_VERIFIED'
        ELSE 'CREDENTIAL_VERIFICATION_FAILED' END,
    completed_at = clock_timestamp()
FROM (
    SELECT attempt.id, attempt.probe_model_id <> '' AS is_probe,
           observation.failure = 'NONE' AND observation.observed_at >= attempt.requested_at
           AND observation.source = CASE WHEN attempt.probe_model_id = '' THEN 'REMOTE_API' ELSE 'MODEL_PROBE' END
           AS verified
    FROM control_plane.provider_account_verifications attempt
    JOIN control_plane.provider_model_catalog_observations observation ON observation.task_id = attempt.model_catalog_task_id
    WHERE attempt.model_catalog_task_id = @task_id::uuid
      AND attempt.state = 'PENDING' AND attempt.deadline > clock_timestamp()
      AND observation.account_version = attempt.account_version
      AND observation.provider_credential_revision_id = attempt.provider_credential_revision_id
) result
WHERE verification.id = result.id;
