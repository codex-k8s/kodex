-- name: repository_bootstrap_task_message_audit :exec
INSERT INTO control_plane.audit_events (
    ref, organization_id, project_id, actor_id, action, resource_kind,
    resource_ref, outcome, safe_summary, correlation_ref
)
VALUES (@audit_ref,@organization_id::uuid,@project_id::uuid,@actor_id::uuid,
        'instructions.initial_task_message_upgraded','INSTRUCTIONS',
        @agent_ref,'SUCCEEDED','i18n:AGENT_INSTRUCTIONS_UPDATED',@revision_ref);
