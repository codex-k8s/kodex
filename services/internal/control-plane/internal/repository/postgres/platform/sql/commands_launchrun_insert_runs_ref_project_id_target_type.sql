-- name: commands_launchrun_insert_runs_ref_project_id_target_type :one
INSERT INTO control_plane.runs(
    ref, organization_id, project_id, session_id, workflow_version_id,
    target_type, target_ref, source, title, title_source, task, input,
    state, initiated_by, concurrency_limit, notification_channels, notification_personal_explicit, presentation_metadata
) VALUES (
    @run_ref, @organization_id::uuid, @project_id::uuid, @session_id::uuid,
    NULLIF(@workflow_version_id, '')::uuid, @target_type, @target_ref, @source,
    @title, @title_source, @task, @input, 'QUEUED',
    @initiated_by::uuid, @concurrency_limit, @notification_channels::jsonb, @notification_personal_explicit,
    CASE WHEN @ui_locale::text IN ('ru', 'en') THEN jsonb_build_object('userLocale', @ui_locale::text) ELSE '{}'::jsonb END
)
RETURNING id::text
