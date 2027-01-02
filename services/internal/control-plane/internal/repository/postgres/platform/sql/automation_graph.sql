-- name: automation_graph :many
SELECT v.source_type,v.source_ref,t->>'kind',t->>'targetRef'
FROM control_plane.automation_rules r JOIN control_plane.automation_revisions v
  ON v.rule_id=r.id AND v.revision=r.current_revision
CROSS JOIN LATERAL jsonb_array_elements(v.definition->'targets') t
WHERE r.organization_id=$1::uuid AND r.project_id=$2::uuid AND r.ref<>$3
 AND r.state IN ('ACTIVE','PAUSED') AND v.source_kind='RUN_FINISHED' AND t->>'kind'<>'WEBHOOK'
