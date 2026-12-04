SELECT state
FROM control_plane.runtime_leases
WHERE ref=$1;
