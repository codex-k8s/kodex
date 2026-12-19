SELECT EXISTS (
    SELECT 1 FROM control_plane.vfs_result_files
    WHERE artifact_id = $1 AND folder_path = $2
);
