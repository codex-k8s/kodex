-- name: repository_bootstrap_audit_project_image_binding :exec
INSERT INTO control_plane.audit_events (
    ref, organization_id, project_id, actor_id, action, resource_kind,
    resource_ref, outcome, safe_summary, correlation_ref
)
VALUES (@audit_ref,@organization_id::uuid,@project_id::uuid,@actor_id::uuid,
        'runtime_environment.project_default_image_bound','AGENT_RUNTIME_CONFIGURATION',
        @agent_ref,'SUCCEEDED','i18n:AGENT_RUNTIME_ENVIRONMENT_BOUND','bootstrap');
