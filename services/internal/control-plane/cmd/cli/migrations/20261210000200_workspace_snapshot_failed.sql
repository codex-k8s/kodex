-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout = '8s';
SET LOCAL statement_timeout = '30s';

-- Окончательный отказ снимка относится к текущему поколению рабочей области
-- и подтверждённой остановке писателя. Поколение native-истории ведётся отдельно.
-- +goose StatementBegin
CREATE FUNCTION control_plane.session_workspace_snapshot_failed(uuid, uuid, uuid) RETURNS boolean
LANGUAGE sql STABLE SECURITY INVOKER SET search_path = pg_catalog AS $$
    SELECT $2 IS NOT NULL AND EXISTS (
        SELECT 1
        FROM control_plane.session_workspace_storage w
        JOIN control_plane.session_archive_tasks t
          ON t.workspace_id = w.id AND t.workspace_generation = w.generation
         AND t.organization_id = w.organization_id AND t.project_id = w.project_id AND t.session_id = w.session_id
         AND t.workspace_input->>'quiescence' = w.quiescence_record
        WHERE w.organization_id = $1 AND w.project_id = $2 AND w.session_id = $3
          AND w.state = 'CHECKPOINT_PENDING' AND w.writer_released AND w.quiescence_record <> ''
          AND t.kind = 'SNAPSHOT' AND t.state = 'DEAD_LETTER'
    );
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION control_plane.session_workspace_snapshot_failed(uuid, uuid, uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION control_plane.session_workspace_snapshot_failed(uuid, uuid, uuid) TO control_plane_runtime;

ALTER TABLE control_plane.work_message_deliveries
    DROP CONSTRAINT work_message_deliveries_reason_check,
    ADD CONSTRAINT work_message_deliveries_reason_check CHECK (
        reason IN (
            '', 'SESSION_REQUIRES_CONTINUATION', 'DELIVERY_UNAVAILABLE', 'ACCESS_REVOKED',
            'ATTACHMENT_ACCESS_DENIED', 'ATTACHMENT_SESSION_UNAVAILABLE', 'ATTACHMENT_FORMAT_UNSUPPORTED',
            'SESSION_NOT_PAUSED', 'SESSION_NOT_RESUMABLE', 'SESSION_STOP_PENDING', 'SESSION_NO_PENDING_DELIVERY'
        ) OR (state = 'FAILED' AND reason IN ('CANCEL_OUTCOME_UNKNOWN', 'WORKSPACE_SNAPSHOT_FAILED'))
    );

RESET ROLE;

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
    RAISE EXCEPTION 'Workspace snapshot failure migration is forward-only';
END $$;
-- +goose StatementEnd
