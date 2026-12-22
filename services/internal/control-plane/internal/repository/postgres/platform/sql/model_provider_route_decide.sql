-- name: model_provider_route_decide :one
SELECT ref, provider_id, registration_sha256, state, version, problem_code, submitted_at, updated_at
FROM control_plane.decide_provider_route(@organization_id::uuid, @actor_id::uuid, @ref,
    @expected_version::bigint, @plan_sha256, @reason_code);
