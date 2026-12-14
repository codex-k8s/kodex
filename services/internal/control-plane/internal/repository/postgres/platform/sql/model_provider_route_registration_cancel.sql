-- name: model_provider_route_registration_cancel :one
UPDATE control_plane.model_provider_route_registrations
SET state = 'CANCELLED', version = version + 1, updated_at = clock_timestamp()
WHERE organization_id = @organization_id::uuid
    AND ref = @ref AND state = 'SUBMITTED' AND version = @expected_version
RETURNING ref, provider_id, registration_sha256, state, version, problem_code, submitted_at, updated_at;
