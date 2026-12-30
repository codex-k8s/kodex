-- name: automation_delivery_candidate :one
SELECT p.id::text,p.ref,a.ref
FROM control_plane.automation_actions a
JOIN control_plane.automation_events e ON e.id=a.event_id
JOIN control_plane.automation_rules r ON r.id=e.rule_id
JOIN control_plane.automation_revisions v ON v.rule_id=e.rule_id AND v.revision=e.revision
JOIN control_plane.projects p ON p.id=a.project_id
WHERE a.organization_id=$1::uuid AND a.target_type='WEBHOOK'
 AND a.state IN ('QUEUED','RETRY_WAIT','CLAIMED','SENDING')
 AND a.next_attempt_at<=statement_timestamp() AND p.lifecycle='ACTIVE'
 AND (a.state IN ('CLAIMED','SENDING') OR r.current_revision<>e.revision OR r.state='ARCHIVED'
     OR (r.state='ACTIVE' AND (SELECT count(*) FROM control_plane.automation_actions live
           JOIN control_plane.automation_events src ON src.id=live.event_id
           WHERE src.rule_id=r.id AND live.state IN ('CLAIMED','SENDING','STARTED'))<(v.definition->>'maxConcurrent')::int))
ORDER BY a.next_attempt_at,a.id LIMIT 1
