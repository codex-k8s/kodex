-- name: automation_launch_project :one
SELECT p.id::text, p.ref
FROM control_plane.automation_actions a
JOIN control_plane.automation_events e ON e.id=a.event_id
JOIN control_plane.automation_rules r ON r.id=e.rule_id
JOIN control_plane.projects p ON p.id=a.project_id AND p.organization_id=a.organization_id
WHERE a.organization_id=$1::uuid AND p.lifecycle='ACTIVE' AND e.state='ROUTED'
 AND a.target_type IN ('AGENT','WORKFLOW') AND a.state='PENDING' AND a.run_id IS NULL
 AND a.next_attempt_at<=statement_timestamp()
 AND (r.state<>'PAUSED' OR r.current_revision<>e.revision OR a.created_at<=statement_timestamp()-interval '24 hours')
ORDER BY a.next_attempt_at,a.id LIMIT 1
