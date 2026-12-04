-- name: telegram_personal_destination__revoke :one
UPDATE control_plane.integration_connections
SET enabled=false,state='DISABLED',masked_credentials_state='NOT_CONFIGURED',
 credential_revision_id=NULL,credential_materialization_ref=NULL,
 last_test_summary='',last_tested_at=NULL,version=version+1,updated_at=clock_timestamp()
WHERE organization_id=@organization_id::uuid AND id=@connection_id::uuid
 AND personal_telegram AND lifecycle_state='ACTIVE' AND version=@version
RETURNING version;
