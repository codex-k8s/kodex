-- name: installation_backup_request :one
SELECT control_plane.request_installation_backup($1::uuid,$2::uuid,$3::bigint,$4::text,$5::text);
