-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout = '8s';
SET LOCAL statement_timeout = '30s';

-- Ноль означает наследование. Существующие файлы и закреплённые версии сохраняются.
ALTER TABLE control_plane.agents
    ADD COLUMN file_size_limit_mib integer NOT NULL DEFAULT 0 CHECK (file_size_limit_mib BETWEEN 0 AND 512),
    ADD COLUMN delivery_size_limit_mib integer NOT NULL DEFAULT 0 CHECK (delivery_size_limit_mib BETWEEN 0 AND 8);

ALTER TABLE control_plane.work_message_deliveries
    DROP CONSTRAINT work_message_deliveries_reason_check,
    ADD CONSTRAINT work_message_deliveries_reason_check CHECK (
        reason IN (
            '', 'SESSION_REQUIRES_CONTINUATION', 'DELIVERY_UNAVAILABLE', 'ACCESS_REVOKED',
            'ATTACHMENT_ACCESS_DENIED', 'ATTACHMENT_SESSION_UNAVAILABLE', 'ATTACHMENT_FORMAT_UNSUPPORTED', 'FILE_SIZE_LIMIT_EXCEEDED',
            'SESSION_NOT_PAUSED', 'SESSION_NOT_RESUMABLE', 'SESSION_STOP_PENDING', 'SESSION_NO_PENDING_DELIVERY'
        ) OR (state = 'FAILED' AND reason IN ('CANCEL_OUTCOME_UNKNOWN', 'WORKSPACE_SNAPSHOT_FAILED'))
    );

RESET ROLE;

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
    RAISE EXCEPTION 'Agent file limit migration is forward-only';
END $$;
-- +goose StatementEnd
