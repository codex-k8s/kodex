-- name: provider_route_review_fixture :exec
INSERT INTO control_plane.provider_route_reviews (
 request_id, request_version, registration_sha256, step, plan_sha256, catalog_sha256, cluster_uid, namespace_uid, expires_at, addresses
)
SELECT id,version,registration_sha256,'VERIFIED',$2,$3,$4::uuid,$5::uuid,clock_timestamp()+$6::interval,ARRAY['8.8.8.8/32']
FROM control_plane.model_provider_route_registrations WHERE ref=$1
ON CONFLICT(request_id) DO UPDATE SET expires_at=EXCLUDED.expires_at;
