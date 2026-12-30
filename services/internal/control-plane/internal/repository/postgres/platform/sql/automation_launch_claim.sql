-- name: automation_launch_claim :one
SELECT a.id::text,a.ref,a.branch_key,a.target_type,a.target_ref,a.target_version,a.input,a.files,a.attempt,
 e.ref,e.depth,e.event_type,coalesce(e.source_run_id::text,''),coalesce(e.source_run_version,0),
 v.created_by::text,coalesce(pub.ref,''),v.definition,coalesce(r.state='ACTIVE' AND r.current_revision=e.revision,false),
 a.created_at<=statement_timestamp()-interval '24 hours'
FROM control_plane.automation_actions a
JOIN control_plane.automation_events e ON e.id=a.event_id
JOIN control_plane.automation_rules r ON r.id=e.rule_id
JOIN control_plane.automation_revisions v ON v.rule_id=e.rule_id AND v.revision=e.revision
LEFT JOIN control_plane.subjects pub ON pub.organization_id=e.organization_id AND pub.id=v.created_by AND pub.active
WHERE a.organization_id=$1::uuid AND a.project_id=$2::uuid AND e.state='ROUTED'
 AND a.target_type IN ('AGENT','WORKFLOW') AND a.state='PENDING' AND a.run_id IS NULL
 AND a.next_attempt_at<=statement_timestamp()
 AND (r.state<>'PAUSED' OR r.current_revision<>e.revision OR a.created_at<=statement_timestamp()-interval '24 hours')
ORDER BY a.next_attempt_at,a.id LIMIT 1 FOR UPDATE OF a SKIP LOCKED
