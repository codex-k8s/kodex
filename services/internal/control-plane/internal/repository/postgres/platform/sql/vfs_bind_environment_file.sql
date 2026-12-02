-- name: vfs_bind_environment_file :exec
INSERT INTO control_plane.artifact_bindings(artifact_id,target_kind,target_ref,created_by,environment_version_id)
VALUES (@artifact_id::uuid,'ENVIRONMENT_KNOWLEDGE',@target_ref,@actor_id::uuid,@environment_version_id::uuid)
ON CONFLICT (artifact_id,target_kind,target_ref) DO NOTHING;
