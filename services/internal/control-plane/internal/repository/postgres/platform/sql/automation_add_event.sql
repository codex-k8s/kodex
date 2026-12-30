-- name: automation_add_event :one
INSERT INTO control_plane.automation_events(ref,organization_id,project_id,rule_id,revision,event_key,event_type,event_digest,
 state,reason,initiated_by,chain_id,depth,input)
SELECT $4,r.organization_id,r.project_id,r.id,r.current_revision,$5,$6,$7,'PENDING',$8,v.created_by,gen_random_uuid(),0,$9::jsonb
FROM control_plane.automation_rules r JOIN control_plane.automation_revisions v
  ON v.rule_id=r.id AND v.revision=r.current_revision
WHERE r.organization_id=$1::uuid AND r.project_id=$2::uuid AND r.ref=$3 AND r.state='ACTIVE'
  AND r.current_revision=$10
RETURNING id::text
