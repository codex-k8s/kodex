UPDATE control_plane.integration_grants
SET approval_policy = 'NONE', approval_scope_paths = '{}'::text[]
WHERE ref = $1;
