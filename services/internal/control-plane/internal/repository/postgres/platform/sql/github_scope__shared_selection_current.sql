-- name: github_scope__shared_selection_current :one
SELECT COALESCE(public_configuration->>'service_identity'=@service_identity AND
  public_configuration->>'scope_kind'='SELECTED' AND (public_configuration->>'repositories')::jsonb=@repositories::jsonb,false)
FROM control_plane.integration_connections
WHERE id=@connection_id::uuid AND organization_id=@organization_id::uuid
