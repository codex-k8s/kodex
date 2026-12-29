-- name: commands_resolve_enabled_runtime_profile :one
SELECT stable_key, name, provider, model, runtime_revision
FROM control_plane.selectable_runtime_profiles(@organization_id::uuid, @actor_id::uuid)
WHERE stable_key = @profile_ref
