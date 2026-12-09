-- name: mattermost_subscription_connection :one
SELECT connection.id::text, connection.version, credential.id::text,
       COALESCE(identity.id::text,''), COALESCE(identity.version,0)
FROM control_plane.integration_connections connection
JOIN control_plane.integration_credential_revisions credential ON credential.id=connection.credential_revision_id
 AND credential.organization_id=connection.organization_id AND credential.connection_id=connection.id
LEFT JOIN LATERAL (
 SELECT candidate.id, candidate.version, count(*) OVER () AS match_count
 FROM control_plane.interaction_identities candidate
 JOIN control_plane.subjects subject ON subject.id=candidate.subject_id AND subject.organization_id=candidate.organization_id
 WHERE candidate.organization_id=connection.organization_id AND candidate.connection_id=connection.id
   AND candidate.connection_version=connection.version AND candidate.state='ACTIVE'
   AND candidate.subject_id=NULLIF(@subject_id,'')::uuid AND subject.active AND subject.kind='USER'
   AND candidate.external_user_digest=encode(digest(@recipient_user_id::text,'sha256'),'hex')
 ORDER BY candidate.ref
 LIMIT 2
) identity ON true
WHERE connection.organization_id=@organization_id::uuid AND connection.ref=@connection_ref
  AND connection.definition_key='mattermost' AND connection.credential_policy='PROJECT_SHARED'
  AND connection.enabled AND connection.lifecycle_state='ACTIVE' AND connection.state='CONNECTED'
  AND control_plane.integration_connection_configuration_ready(connection.id)
  AND (@subject_id='' OR identity.match_count=1)
FOR SHARE OF connection,credential;
