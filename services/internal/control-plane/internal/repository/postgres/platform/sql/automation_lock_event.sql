-- name: automation_lock_event :one
SELECT e.id::text,e.ref,r.ref,e.version,e.revision,e.event_type,e.state,e.reason,e.input,
       (e.source_run_id IS NOT NULL OR left(e.event_key,5)='test_'),r.state,coalesce(r.current_revision,0),v.definition
 FROM control_plane.automation_events e JOIN control_plane.automation_rules r ON r.id=e.rule_id
 JOIN control_plane.automation_revisions v ON v.rule_id=e.rule_id AND v.revision=e.revision
 WHERE (e.source_run_id IS NULL OR EXISTS(
   SELECT 1 FROM control_plane.catalog_access_targets target
   WHERE target.organization_id=e.organization_id AND target.project_id=e.project_id
   AND target.id=e.source_run_id AND target.kind='RUN'
   AND control_plane.private_chat_allowed(e.organization_id,$5::uuid,'RUN',target.id)
   AND control_plane.catalog_resource_visible(e.organization_id,$5::uuid,'run.view','RUN',
        target.id,target.project_id,target.owner_id,target.related_ids,statement_timestamp(),false)))
 AND e.organization_id=$1::uuid AND e.project_id=$2::uuid
   AND (e.ref=$3 OR EXISTS (SELECT 1 FROM control_plane.automation_actions a WHERE a.event_id=e.id AND a.ref=$4))
 FOR UPDATE OF e
