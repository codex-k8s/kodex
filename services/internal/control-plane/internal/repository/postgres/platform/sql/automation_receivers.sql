-- name: automation_receivers :many
SELECT c.ref,p.ref,c.version,c.name,c.origin,c.path,c.auth_scheme,c.idempotent,c.enabled
FROM control_plane.automation_receivers c
JOIN control_plane.projects p ON p.organization_id=c.organization_id AND p.id=c.project_id
WHERE c.organization_id=$1::uuid AND c.project_id=$2::uuid AND p.lifecycle='ACTIVE'
 AND ($3='' OR c.ref=$3) AND c.ref>$4 ORDER BY c.ref LIMIT $5
