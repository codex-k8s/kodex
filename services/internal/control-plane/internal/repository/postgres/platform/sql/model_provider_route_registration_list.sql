-- name: model_provider_route_registration_list :many
SELECT ref, provider_id, registration_sha256, state, version, problem_code, submitted_at, updated_at
FROM control_plane.model_provider_route_registrations
WHERE organization_id = @organization_id::uuid
ORDER BY updated_at DESC, ref DESC
LIMIT @row_limit;
