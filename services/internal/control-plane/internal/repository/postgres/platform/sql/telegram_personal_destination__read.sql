-- name: telegram_personal_destination__read :one
SELECT connection.id::text,connection.ref,connection.version,connection.state,connection.enabled,
 connection.public_configuration->>'chat_id',(connection.public_configuration->>'bot_id')::bigint,
 connection.credential_revision_id IS NOT NULL
FROM control_plane.telegram_personal_destinations destination
JOIN control_plane.integration_connections connection ON connection.organization_id=destination.organization_id
 AND connection.id=destination.connection_id AND connection.personal_telegram
JOIN control_plane.subjects subject ON subject.organization_id=destination.organization_id AND subject.id=destination.subject_id
 AND subject.active AND subject.kind='USER'
WHERE destination.organization_id=@organization_id::uuid AND destination.project_id=@project_id::uuid
 AND destination.subject_id=@subject_id::uuid AND connection.lifecycle_state='ACTIVE';
