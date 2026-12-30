-- name: application_release__write :execrows
UPDATE control_plane.integration_invocations
SET application_state=@state, application_version=application_version+1, application_generation=@generation::bigint,
    application_lease=@lease::jsonb, application_deadline=@deadline::timestamptz, application_evidence=@evidence::jsonb,
    application_source=CASE WHEN @state='BUILDING' THEN application_source ELSE NULL END
WHERE organization_id=@organization_id::uuid AND id=@id::uuid AND application_version=@version::bigint
  AND (application_deadline IS NULL OR application_deadline>clock_timestamp());
