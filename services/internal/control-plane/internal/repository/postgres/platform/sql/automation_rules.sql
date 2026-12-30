-- name: automation_rules :many
SELECT r.ref,p.ref,r.version,r.name,r.state,r.draft,coalesce(r.endpoint_ref,''),r.updated_at,
       coalesce(r.current_revision,0),coalesce(v.digest,''),v.definition,v.created_at
FROM control_plane.automation_rules r
JOIN control_plane.projects p ON p.organization_id=r.organization_id AND p.id=r.project_id
LEFT JOIN control_plane.automation_revisions v ON v.rule_id=r.id AND v.revision=r.current_revision
WHERE r.organization_id=$1::uuid AND r.project_id=$2::uuid AND p.lifecycle='ACTIVE'
  AND ($3='' OR r.ref=$3) AND ($4='' OR r.state=$4) AND strpos(lower(r.name),lower($5))>0
  AND r.ref>$6 ORDER BY r.ref LIMIT $7
