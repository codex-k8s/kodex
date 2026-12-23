-- name: project_file_folder_exists :one
SELECT EXISTS(SELECT 1 FROM control_plane.project_file_folders WHERE project_id=$1::uuid AND path=$2);
