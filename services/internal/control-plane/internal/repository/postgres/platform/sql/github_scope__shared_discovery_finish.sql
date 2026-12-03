-- name: github_scope__shared_discovery_finish :exec
UPDATE control_plane.integration_github_service_discovery
SET observation=@observation::jsonb
WHERE test_id=@test_id::uuid AND observation IS NULL AND requested_page=@page
