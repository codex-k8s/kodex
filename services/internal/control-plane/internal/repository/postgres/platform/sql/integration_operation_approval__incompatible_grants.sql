-- name: integration_operation_approval__incompatible_grants :one
SELECT EXISTS (
    SELECT 1
      FROM control_plane.integration_grants grant_row
     WHERE grant_row.organization_id = @organization_id::uuid
       AND grant_row.connection_id = @connection_id::uuid
       AND grant_row.enabled
       AND NOT control_plane.integration_approval_policy_meets_minimum(
           grant_row.approval_policy, @minimum_policies::jsonb ->> grant_row.capability_key)
);
