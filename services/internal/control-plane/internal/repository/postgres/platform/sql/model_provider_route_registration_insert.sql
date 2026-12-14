-- name: model_provider_route_registration_insert :one
INSERT INTO control_plane.model_provider_route_registrations (
    ref, organization_id, submitted_by, provider_id, registration, registration_sha256, state, version
) VALUES (
    @ref, @organization_id::uuid, @actor_id::uuid, @provider_id, @registration, @registration_sha256, 'SUBMITTED', 1
)
RETURNING ref, provider_id, registration_sha256, state, version, problem_code, submitted_at, updated_at;
