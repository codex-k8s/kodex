-- name: assistant_configuration_catalog__profile :one
SELECT provider FROM control_plane.selectable_runtime_profiles(@organization_id::uuid, @actor_id::uuid)
WHERE stable_key=@profile_ref;
