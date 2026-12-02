-- name: github_scope__shared_discovery_request :exec
INSERT INTO control_plane.integration_github_service_discovery(test_id,requested_page)
VALUES (@test_id::uuid,@page)
