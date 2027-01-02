-- name: git_transfer__invocation :one
SELECT r.project_id::text FROM control_plane.integration_invocations i
JOIN control_plane.runs r ON r.id=i.run_id
JOIN control_plane.projects p ON p.id=r.project_id AND p.lifecycle='ACTIVE'
WHERE i.id=@id::uuid AND i.organization_id=@org::uuid AND i.lease_ref=@lease AND i.claimed_lease_ref=@lease
 AND i.generation=@generation AND i.effect_fence_digest=@digest AND i.claimed_fence_digest=@digest AND i.workload_instance=@instance
 AND i.state='RUNNING' AND i.claimed_workload='integration-gateway' AND i.lease_expires_at>clock_timestamp() AND NOT i.claimed_recovery_read_only
 AND (NOT @personal::boolean OR EXISTS(
  SELECT 1 FROM control_plane.integration_personal_invocation_admissions a
    JOIN control_plane.integration_personal_invocation_credentials pin ON pin.invocation_id=i.id
    JOIN control_plane.integration_personal_credential_revisions revision ON revision.id=pin.credential_revision_id
    WHERE a.invocation_id=i.id AND a.generation=i.generation AND a.lease_ref=i.lease_ref AND a.fence_digest=i.effect_fence_digest
    AND a.workload_instance=i.workload_instance AND NOT a.recovery_read_only AND pin.binding_id::text=@binding
    AND pin.binding_generation=@binding_generation AND revision.ref=@credential))
FOR UPDATE OF i;
