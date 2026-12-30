-- name: automation_delivery_current :one
SELECT a.id::text,a.ref,a.delivery_id,a.target_ref,a.target_version,a.attempt,a.generation,a.input_digest,
 a.state,a.next_attempt_at<=clock_timestamp(),a.branch_key,a.files,
 e.state='ROUTED' AND r.state='ACTIVE' AND r.current_revision=e.revision AND c.enabled AND c.version=a.target_version AND c.ref=a.target_ref,
 r.state='PAUSED' AND r.current_revision=e.revision, v.definition,
 coalesce(who.ref,''), left(e.event_key,5)='test_',coalesce(root.ref,''),
 c.origin,c.path,c.auth_scheme,c.signing_key,c.bearer_key,c.idempotent,
 coalesce(t.lease_ref,''),coalesce(t.fence_digest,''),coalesce(t.workload_instance,''),t.expires_at,
 coalesce(t.outcome,''),coalesce(t.receipt_digest,''),clock_timestamp(),
 (SELECT count(*) FROM control_plane.automation_actions live
  JOIN control_plane.automation_events src ON src.id=live.event_id
  WHERE src.rule_id=r.id AND live.state IN ('CLAIMED','SENDING','STARTED'))
FROM control_plane.automation_actions a
JOIN control_plane.automation_events e ON e.id=a.event_id
JOIN control_plane.automation_rules r ON r.id=e.rule_id
JOIN control_plane.automation_revisions v ON v.rule_id=e.rule_id AND v.revision=e.revision
JOIN control_plane.automation_receivers c ON c.id=a.receiver_id
LEFT JOIN control_plane.subjects who ON who.organization_id=e.organization_id AND who.active
  AND who.id=CASE WHEN left(e.event_key,5)='test_' THEN e.initiated_by ELSE v.created_by END
LEFT JOIN control_plane.runs root ON root.id=e.source_run_id AND root.project_id=e.project_id
 AND root.organization_id=e.organization_id AND root.version=e.source_run_version AND root.state=e.event_type
 AND root.target_type=v.source_type AND root.target_ref=v.source_ref AND root.automation_target_version=v.source_version
LEFT JOIN control_plane.automation_attempts t ON t.action_id=a.id AND t.generation=a.generation
WHERE a.organization_id=$1::uuid AND a.project_id=$2::uuid AND a.ref=$3 AND a.target_type='WEBHOOK'
 AND a.delivery_id IS NOT NULL AND a.input IS NOT NULL
FOR UPDATE OF a,e
