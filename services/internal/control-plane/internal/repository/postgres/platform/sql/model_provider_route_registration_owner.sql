-- name: model_provider_route_registration_owner :one
SELECT version
FROM control_plane.model_provider_route_registrations
WHERE organization_id = @organization_id::uuid AND ref = @ref
FOR UPDATE;
