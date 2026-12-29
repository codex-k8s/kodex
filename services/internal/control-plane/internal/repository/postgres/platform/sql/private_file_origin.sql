-- name: private_file_origin :one
SELECT control_plane.private_file_origin_allowed($1::uuid, $2::uuid, $3::uuid)
