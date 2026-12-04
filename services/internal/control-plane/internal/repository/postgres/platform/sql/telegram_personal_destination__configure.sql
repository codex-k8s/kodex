-- name: telegram_personal_destination__configure :one
UPDATE control_plane.integration_connections
SET public_configuration=@configuration::jsonb,enabled=true,state='TESTING',masked_credentials_state='CONFIGURED',
 credential_revision_id=COALESCE(NULLIF(@credential_id,'')::uuid,credential_revision_id),
 credential_materialization_ref=COALESCE(NULLIF(@materialization_ref,''),credential_materialization_ref),
 last_test_summary='',last_tested_at=NULL,version=version+1,updated_at=clock_timestamp()
WHERE organization_id=@organization_id::uuid AND id=@connection_id::uuid AND personal_telegram AND lifecycle_state='ACTIVE'
 AND version=@version AND (NULLIF(@credential_id,'') IS NOT NULL OR credential_revision_id IS NOT NULL)
RETURNING version;
