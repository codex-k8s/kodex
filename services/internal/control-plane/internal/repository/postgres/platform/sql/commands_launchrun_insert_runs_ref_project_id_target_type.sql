-- name: commands_launchrun_insert_runs_ref_project_id_target_type :one
INSERT INTO control_plane.runs(
    ref, organization_id, project_id, session_id, workflow_version_id,
    target_type, target_ref, source, title, title_source, task, input,
    state, initiated_by, concurrency_limit, notification_channels, notification_personal_explicit
) VALUES (
    @run_ref, @organization_id::uuid, @project_id::uuid, @session_id::uuid,
    NULLIF(@workflow_version_id, '')::uuid, @target_type, @target_ref, @source,
    @title, @title_source, @task, @input, 'QUEUED',
    @initiated_by::uuid, @concurrency_limit, @notification_channels::jsonb, @notification_personal_explicit
)
RETURNING id::text
