-- name: automation_revisions :many
SELECT v.revision,v.digest,v.definition,v.created_at
FROM control_plane.automation_rules r JOIN control_plane.automation_revisions v ON v.rule_id=r.id
WHERE r.organization_id=$1::uuid AND r.project_id=$2::uuid AND r.ref=$3
  AND ($4::bigint=0 OR v.revision<$4)
ORDER BY v.revision DESC LIMIT $5
