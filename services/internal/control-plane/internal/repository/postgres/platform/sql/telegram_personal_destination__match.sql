-- name: telegram_personal_destination__match :one
SELECT connection.personal_telegram,
 EXISTS (SELECT 1 FROM control_plane.telegram_personal_destinations destination
   WHERE destination.organization_id=connection.organization_id AND destination.connection_id=connection.id
    AND destination.project_id=@project_id::uuid AND destination.subject_id=NULLIF(@subject_id,'')::uuid)
FROM control_plane.integration_connections connection
WHERE connection.organization_id=@organization_id::uuid AND connection.ref=@connection_ref AND connection.lifecycle_state='ACTIVE';
