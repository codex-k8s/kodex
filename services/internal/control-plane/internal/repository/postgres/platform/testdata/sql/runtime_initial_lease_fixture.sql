UPDATE control_plane.runtime_leases
SET expires_at=clock_timestamp()+interval '60 seconds'
WHERE ref=$1 AND state='CLAIMED' AND expires_at>clock_timestamp()
RETURNING id::text,expires_at
