-- name: vfs_artifact_folder_create :exec
INSERT INTO control_plane.vfs_knowledge_files(artifact_id,folder_path)
SELECT id,@folder_path FROM control_plane.artifact_heads
WHERE organization_id=@organization_id::uuid AND ref=@artifact_ref;
