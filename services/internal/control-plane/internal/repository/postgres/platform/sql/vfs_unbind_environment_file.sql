-- name: vfs_unbind_environment_file :exec
DELETE FROM control_plane.artifact_bindings
WHERE artifact_id=@artifact_id::uuid AND target_kind='ENVIRONMENT_KNOWLEDGE' AND target_ref=@target_ref;
