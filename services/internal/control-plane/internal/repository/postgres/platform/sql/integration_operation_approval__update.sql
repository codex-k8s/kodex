-- name: integration_operation_approval__update :one
UPDATE control_plane.integration_connections
   SET approval_minimum_policies = @minimum_policies::jsonb,
       version = version + 1,
       updated_at = clock_timestamp()
 WHERE organization_id = @organization_id::uuid
   AND id = @connection_id::uuid
   AND lifecycle_state = 'ACTIVE'
   AND version = @connection_version
RETURNING version;
