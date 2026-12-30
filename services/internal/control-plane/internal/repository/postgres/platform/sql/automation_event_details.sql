-- name: automation_event_details :many
SELECT e.ref,a.ref,a.version,a.branch_key,a.state,a.reason,coalesce(child.ref,''),a.attempt,coalesce(a.delivery_id,''),
  CASE WHEN a.state IN ('RETRY_WAIT','PENDING','QUEUED') THEN a.next_attempt_at END,
  coalesce(t.attempt,0),coalesce(t.outcome,''),coalesce(t.code,''),coalesce(t.http_status,0),t.created_at,t.completed_at,
  a.run_id IS NULL AND a.input IS NOT NULL AND a.attempt<100 AND r.state='ACTIVE'
   AND r.current_revision=e.revision AND e.state='ROUTED' AND (a.target_type<>'WEBHOOK' OR c.id IS NOT NULL)
   AND (a.state IN ('FAILED','DEAD_LETTER','REJECTED') OR a.state='UNKNOWN' AND coalesce(c.idempotent,false))
FROM control_plane.automation_events e JOIN control_plane.automation_actions a ON a.event_id=e.id
JOIN control_plane.automation_rules r ON r.id=e.rule_id
LEFT JOIN control_plane.runs child ON child.id=a.run_id AND child.organization_id=e.organization_id AND child.project_id=e.project_id
LEFT JOIN control_plane.automation_receivers c ON c.id=a.receiver_id AND c.version=a.target_version AND c.enabled
LEFT JOIN control_plane.automation_attempts t ON t.action_id=a.id
WHERE e.organization_id=$1::uuid AND e.project_id=$2::uuid AND e.ref=ANY($3::text[])
ORDER BY e.ref,a.created_at,a.branch_key,t.generation
