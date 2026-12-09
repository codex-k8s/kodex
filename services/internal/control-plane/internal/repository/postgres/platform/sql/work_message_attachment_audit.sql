-- name: work_message_attachment_audit :exec
INSERT INTO control_plane.audit_events(ref,organization_id,project_id,actor_id,action,resource_kind,resource_ref,outcome,safe_summary,correlation_ref)
SELECT @audit_ref,lease.organization_id,run.project_id,@actor_id::uuid,'runtime.execution.work-message.attachments.read','ARTIFACT',
       @artifact_ref,'SUCCEEDED','i18n:RUNTIME_ARTIFACT_READ',@correlation
FROM control_plane.runtime_leases lease
JOIN control_plane.runs run ON run.id=lease.run_id AND run.organization_id=lease.organization_id
WHERE lease.organization_id=@organization_id::uuid AND lease.id=@lease_id::uuid
  AND lease.state='CLAIMED' AND lease.expires_at>clock_timestamp()
  AND control_plane.runtime_execution_before_deadline(lease.organization_id,lease.run_id)
