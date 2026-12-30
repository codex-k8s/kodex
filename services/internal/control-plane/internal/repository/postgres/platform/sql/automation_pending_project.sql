-- name: automation_pending_project :one
SELECT p.id::text,p.ref
FROM control_plane.automation_events e JOIN control_plane.projects p ON p.id=e.project_id
JOIN control_plane.automation_rules r ON r.id=e.rule_id
WHERE e.organization_id=$1::uuid AND e.state='PENDING' AND e.source_run_id IS NOT NULL
 AND (r.state<>'PAUSED' OR r.current_revision<>e.revision) AND p.lifecycle='ACTIVE'
ORDER BY e.created_at,e.id LIMIT 1
