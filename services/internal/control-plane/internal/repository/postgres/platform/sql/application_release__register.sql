-- name: application_release__register :execrows
UPDATE control_plane.integration_invocations
SET application_input=@input::jsonb, application_source=@source::bytea,
    application_state='BUILD_PENDING', application_version=1, application_generation=0,
    application_evidence='{}'::jsonb
WHERE organization_id=@organization_id::uuid AND id=@id::uuid AND state='RUNNING'
  AND lease_expires_at>clock_timestamp() AND application_state IS NULL AND NOT claimed_recovery_read_only;
