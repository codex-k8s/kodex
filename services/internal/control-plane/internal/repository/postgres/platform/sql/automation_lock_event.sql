-- name: automation_lock_event :one
SELECT e.id::text,e.ref,r.ref,e.version,e.revision,e.event_type,e.state,e.reason,e.input,
       (e.source_run_id IS NOT NULL OR left(e.event_key,5)='test_'),r.state,coalesce(r.current_revision,0),v.definition
 FROM control_plane.automation_events e JOIN control_plane.automation_rules r ON r.id=e.rule_id
 JOIN control_plane.automation_revisions v ON v.rule_id=e.rule_id AND v.revision=e.revision
 WHERE e.organization_id=$1::uuid AND e.project_id=$2::uuid
   AND (e.ref=$3 OR EXISTS (SELECT 1 FROM control_plane.automation_actions a WHERE a.event_id=e.id AND a.ref=$4))
 FOR UPDATE OF e
