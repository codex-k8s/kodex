-- name: runtime_renewexecution_update_runtime_leases_expires_at_updated_at :one
UPDATE control_plane.runtime_leases
SET expires_at=GREATEST(expires_at,clock_timestamp()+interval '30 seconds'),
    updated_at=clock_timestamp()
WHERE id=$1::uuid AND state='CLAIMED' AND expires_at>clock_timestamp()
  AND control_plane.runtime_execution_before_deadline(organization_id,run_id)
RETURNING expires_at
