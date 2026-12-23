-- name: installation_availability_request :one
SELECT control_plane.request_installation_availability($1::uuid,$2::uuid,$3::bigint,$4::text);
