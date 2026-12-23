-- name: installation_availability_status :one
SELECT version, plan_sha256, step, offered_until, updated_at, nullif(problem,''), intervals, verified, checking
FROM control_plane.installation_availability WHERE organization_id=$1::uuid;
