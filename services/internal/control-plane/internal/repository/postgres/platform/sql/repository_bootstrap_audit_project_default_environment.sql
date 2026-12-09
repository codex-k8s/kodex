-- name: repository_bootstrap_audit_project_default_environment :exec
INSERT INTO control_plane.audit_events (
    ref, organization_id, project_id, actor_id, action, resource_kind,
    resource_ref, outcome, safe_summary, correlation_ref
)
VALUES (@audit_ref, @organization_id::uuid, @project_id::uuid, @actor_id::uuid,
        'runtime_environment.project_default_image_reconciled', 'RUNTIME_ENVIRONMENT',
        @environment_ref, 'SUCCEEDED', 'i18n:RUNTIME_ENVIRONMENT_PUBLISHED', 'bootstrap');
