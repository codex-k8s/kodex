-- name: workers_completeintegrationtest_select_integration_connection_tests_organization_id_ref :one
SELECT t.id::text,t.connection_id::text,c.ref,t.fence_digest,t.generation,t.state,t.lease_ref,t.lease_expires_at,
       t.attempt,t.created_at,c.definition_key,c.state,c.enabled,t.purpose,c.definition_version,c.definition_digest,COALESCE(t.credential_kind,''),
       COALESCE(discovery.requested_page,0), t.input_snapshot->'configuration', c.personal_telegram
FROM control_plane.integration_connection_tests t
LEFT JOIN control_plane.integration_github_service_discovery discovery ON discovery.test_id=t.id
JOIN control_plane.integration_connections c ON c.id=t.connection_id
WHERE t.organization_id=$1::uuid AND t.ref=$2 AND t.claimed_workload=$3 AND t.state='CLAIMED'
  AND (NOT c.personal_telegram OR ($3='interaction-gateway' AND c.state='TESTING' AND c.enabled
    AND t.created_at>clock_timestamp()-INTERVAL '2 minutes'
    AND t.input_snapshot->>'connectionVersion'=c.version::text
    AND control_plane.telegram_personal_destination_current(c.id)))
  AND (t.purpose='OWNER_TEST' OR (
    control_plane.context7_health_refresh_eligible(t.organization_id,c.id)
    AND t.input_snapshot->>'connectionVersion'=c.version::text
    AND t.input_snapshot->'configuration'=c.public_configuration
    AND t.input_snapshot->>'definitionVersion'=c.definition_version
    AND t.input_snapshot->>'definitionDigest'=c.definition_digest
    AND EXISTS (SELECT 1 FROM control_plane.integration_credential_revisions cr
                WHERE cr.id=c.credential_revision_id AND cr.organization_id=c.organization_id
                  AND cr.ref=t.input_snapshot->>'credentialRevisionRef'
                  AND cr.revision::text=t.input_snapshot->>'credentialRevision'
                  AND cr.content_sha256=t.input_snapshot->>'credentialSHA256')
  ))
FOR UPDATE OF t,c
