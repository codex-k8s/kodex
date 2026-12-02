-- name: github_scope__shared_discovery_read :many
SELECT requested.observation
FROM control_plane.integration_github_service_discovery requested
JOIN control_plane.integration_connection_tests test ON test.id=requested.test_id
JOIN control_plane.integration_connections connection ON connection.id=test.connection_id AND connection.organization_id=test.organization_id
JOIN control_plane.integration_credential_revisions token ON token.id=connection.credential_revision_id AND token.organization_id=connection.organization_id
WHERE connection.organization_id=@organization_id::uuid AND connection.ref=@connection_ref
  AND connection.definition_key='github' AND connection.credential_policy='PROJECT_SHARED'
  AND connection.lifecycle_state='ACTIVE' AND connection.enabled AND connection.state='CONNECTED'
  AND test.created_by=@subject_id::uuid AND test.state='SUCCEEDED' AND test.purpose='OWNER_TEST'
  AND test.credential_kind='TOKEN' AND requested.observation IS NOT NULL
  AND test.input_snapshot->>'connectionRef'=connection.ref
  AND test.input_snapshot->'configuration'=connection.public_configuration
  AND test.input_snapshot->>'definitionVersion'=connection.definition_version
  AND test.input_snapshot->>'definitionDigest'=connection.definition_digest
  AND test.input_snapshot->>'credentialRevisionRef'=token.ref
  AND test.input_snapshot->>'credentialRevision'=token.revision::text
  AND test.input_snapshot->>'credentialSHA256'=token.content_sha256
  AND requested.observation->>'login'=connection.public_configuration->>'service_identity'
ORDER BY test.created_at DESC,test.ref DESC
LIMIT @limit
