-- name: vfs_result_file_create :exec
INSERT INTO control_plane.vfs_result_files (artifact_id,folder_path)
VALUES ($1::uuid,$2);
