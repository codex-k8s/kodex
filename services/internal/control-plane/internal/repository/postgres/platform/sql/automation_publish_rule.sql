-- name: automation_publish_rule :exec
WITH published AS (
 INSERT INTO control_plane.automation_revisions(rule_id,organization_id,project_id,created_by,revision,source_kind,
  source_type,source_ref,source_version,definition,digest)
 SELECT id,organization_id,project_id,$3::uuid,coalesce(current_revision,0)+1,
  draft->'source'->>'kind',draft->'source'->>'targetType',draft->'source'->>'targetRef',
  (draft->'source'->>'targetVersion')::bigint,draft,encode(sha256(convert_to(draft::text,'UTF8')),'hex')
 FROM control_plane.automation_rules WHERE id=$1::uuid AND version=$2 AND draft IS NOT NULL AND state<>'ARCHIVED'
 RETURNING rule_id,revision,source_kind
)
UPDATE control_plane.automation_rules r SET current_revision=p.revision,
 state=CASE WHEN r.state='PAUSED' THEN 'PAUSED' ELSE 'ACTIVE' END,
 signing_key=CASE WHEN p.source_kind='WEBHOOK' THEN r.signing_key END,
 endpoint_ref=CASE WHEN p.source_kind='WEBHOOK' THEN r.endpoint_ref END,
 name=r.draft->>'name',draft=NULL,version=r.version+1,updated_at=clock_timestamp()
FROM published p WHERE p.rule_id=r.id
