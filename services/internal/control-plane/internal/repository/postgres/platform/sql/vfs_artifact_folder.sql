-- name: vfs_artifact_folder :one
SELECT COALESCE((SELECT folder_path FROM control_plane.vfs_knowledge_files WHERE artifact_id=@artifact_id::uuid),'');
