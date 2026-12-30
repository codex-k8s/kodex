-- name: runtime_secret__completion_target :one
SELECT id::text, kind
FROM control_plane.runtime_secret_operations
WHERE organization_id = @organization_id::uuid
  AND ref = @operation_ref;
