-- name: automation_files__delivery :one
SELECT e.organization_id::text,e.project_id::text,p.ref,root.ref,actor.ref,c.signing_key,a.files,a.branch_key,v.definition,c.ref,c.version
FROM control_plane.automation_actions a
JOIN control_plane.organizations org ON org.id=a.organization_id AND org.ref=@tenant
JOIN control_plane.automation_events e ON e.id=a.event_id AND e.organization_id=a.organization_id AND e.project_id=a.project_id
JOIN control_plane.automation_rules r ON r.id=e.rule_id AND r.organization_id=e.organization_id AND r.project_id=e.project_id
   AND r.current_revision=e.revision AND r.state='ACTIVE'
JOIN control_plane.automation_revisions v ON v.rule_id=r.id AND v.revision=e.revision AND v.source_kind='RUN_FINISHED'
   AND v.organization_id=r.organization_id AND v.project_id=r.project_id
JOIN control_plane.subjects actor ON actor.organization_id=e.organization_id AND actor.id=v.created_by AND actor.active
JOIN control_plane.automation_receivers c ON c.id=a.receiver_id AND c.ref=a.target_ref AND c.enabled AND c.version=a.target_version
   AND c.organization_id=a.organization_id AND c.project_id=a.project_id
JOIN control_plane.projects p ON p.id=e.project_id AND p.organization_id=e.organization_id AND p.lifecycle='ACTIVE'
JOIN control_plane.runs root ON root.id=e.source_run_id AND root.project_id=e.project_id AND root.organization_id=e.organization_id
   AND root.state=e.event_type AND root.version=e.source_run_version AND root.target_type=v.source_type AND root.target_ref=v.source_ref
   AND root.automation_target_version=v.source_version
WHERE a.delivery_id=@delivery_id AND a.target_type='WEBHOOK'
  AND e.state='ROUTED' AND a.state IN ('SENDING','SUCCEEDED') AND a.created_at>clock_timestamp()-interval '24 hours'
  AND EXISTS (SELECT 1 FROM control_plane.automation_attempts attempt WHERE attempt.action_id=a.id
    AND attempt.generation=a.generation AND attempt.started_at IS NOT NULL
    AND ((a.state='SENDING' AND attempt.outcome='SENDING' AND attempt.expires_at>clock_timestamp())
      OR (a.state='SUCCEEDED' AND attempt.outcome='DELIVERED' AND attempt.completed_at IS NOT NULL)))
;
