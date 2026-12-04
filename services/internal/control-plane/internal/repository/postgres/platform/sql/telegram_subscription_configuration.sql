-- name: telegram_subscription_configuration :one
SELECT connection.public_configuration
FROM control_plane.integration_connections connection
WHERE connection.organization_id=@organization_id::uuid AND connection.id=@connection_id::uuid
 AND connection.definition_key='telegram' AND connection.lifecycle_state='ACTIVE'
 AND (NOT connection.personal_telegram OR EXISTS (
  SELECT 1 FROM control_plane.telegram_personal_destinations destination
  WHERE destination.connection_id=connection.id AND destination.organization_id=connection.organization_id
   AND destination.project_id=@project_id::uuid AND destination.subject_id=NULLIF(@subject_id,'')::uuid));
