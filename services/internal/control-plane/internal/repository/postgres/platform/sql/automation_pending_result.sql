-- name: automation_pending_result :one
SELECT e.id::text,e.event_type,e.source_run_id::text,e.source_run_version,
 r.state='ACTIVE' AND r.current_revision=e.revision,v.definition,coalesce(a.ref,'')
FROM control_plane.automation_events e JOIN control_plane.automation_rules r ON r.id=e.rule_id
JOIN control_plane.automation_revisions v ON v.rule_id=e.rule_id AND v.revision=e.revision
LEFT JOIN control_plane.subjects a ON a.organization_id=e.organization_id AND a.id=v.created_by AND a.active
WHERE e.organization_id=$1::uuid AND e.project_id=$2::uuid AND e.state='PENDING' AND e.source_run_id IS NOT NULL
 AND (r.state<>'PAUSED' OR r.current_revision<>e.revision)
ORDER BY e.created_at,e.id LIMIT 1 FOR UPDATE OF e SKIP LOCKED
