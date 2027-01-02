-- name: personal_credential_test__lock :one
SELECT id::text,input_snapshot,state,version,generation,COALESCE(lease_ref,''),COALESCE(fence_digest,''),
 CASE WHEN state='PROBING' AND credential_kind='TOKEN'
      THEN LEAST(lease_expires_at,probe_admitted_at+@probe_seconds::integer*interval '1 second')
      ELSE lease_expires_at END,
 COALESCE(workload_instance,''),clock_timestamp()
FROM control_plane.integration_personal_credential_tests
WHERE organization_id=@organization_id::uuid AND ref=@ref FOR UPDATE
