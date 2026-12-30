-- name: automation_events :many
SELECT e.ref,e.version,r.ref,e.revision,e.event_type,e.state,e.reason,coalesce(parent.ref,''),
       e.created_at,e.chain_id::text,e.depth,
       r.state='ACTIVE' AND r.current_revision=e.revision AND e.source_run_id IS NULL
       AND e.input IS NOT NULL AND e.event_key NOT LIKE 'test\_%'
       AND NOT EXISTS (SELECT 1 FROM control_plane.automation_actions a WHERE a.event_id=e.id
                       AND a.state IN ('PENDING','QUEUED','RETRY_WAIT','CLAIMED','SENDING','STARTED','UNKNOWN'))
FROM control_plane.automation_events e JOIN control_plane.automation_rules r ON r.id=e.rule_id
LEFT JOIN control_plane.runs parent ON parent.id=e.source_run_id AND parent.project_id=e.project_id AND parent.organization_id=e.organization_id
WHERE (e.source_run_id IS NULL OR EXISTS(
   SELECT 1 FROM control_plane.catalog_access_targets target
   WHERE target.organization_id=e.organization_id AND target.project_id=e.project_id
   AND target.id=e.source_run_id AND target.kind='RUN'
   AND control_plane.private_chat_allowed(e.organization_id,$8::uuid,'RUN',target.id)
   AND control_plane.catalog_resource_visible(e.organization_id,$8::uuid,'run.view','RUN',
        target.id,target.project_id,target.owner_id,target.related_ids,statement_timestamp(),false)))
 AND e.organization_id=$1::uuid AND e.project_id=$2::uuid AND ($3='' OR r.ref=$3)
 AND ($4='' OR e.ref=$4)
 AND ($5='' OR parent.ref=$5 OR EXISTS (
   SELECT 1 FROM control_plane.automation_actions a
    JOIN control_plane.runs child ON child.id=a.run_id AND child.organization_id=e.organization_id AND child.project_id=e.project_id
    WHERE a.event_id=e.id AND child.ref=$5))
 AND ($6='' OR (e.created_at,e.ref)<(SELECT c.created_at,c.ref FROM control_plane.automation_events c
       WHERE c.organization_id=e.organization_id AND c.project_id=e.project_id AND c.ref=$6))
ORDER BY e.created_at DESC,e.ref DESC LIMIT $7
