-- name: automation_lock_graph :one
SELECT pg_advisory_xact_lock(hashtextextended('automation:'||id::text,0)) IS NOT NULL
FROM control_plane.projects WHERE organization_id=$1::uuid AND id=$2::uuid AND ref=$3 AND lifecycle='ACTIVE'
