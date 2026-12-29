-- name: queries_listruntimes_select_runtime_profiles_enabled :many
SELECT stable_key, name, provider, model, runtime_revision
FROM control_plane.selectable_runtime_profiles(@organization_id::uuid, @actor_id::uuid)
ORDER BY name, stable_key
