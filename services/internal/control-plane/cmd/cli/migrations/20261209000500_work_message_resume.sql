-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout = '8s';
SET LOCAL statement_timeout = '30s';

ALTER TABLE control_plane.runs
    ADD COLUMN work_message_pump boolean NOT NULL DEFAULT FALSE;

ALTER TABLE control_plane.work_messages DROP CONSTRAINT work_messages_mode_check;
ALTER TABLE control_plane.work_messages DROP CONSTRAINT work_messages_check;
ALTER TABLE control_plane.work_messages
    ADD CONSTRAINT work_messages_mode_check CHECK (mode IN ('STEER', 'QUEUE', 'INTERRUPT', 'STOP', 'RESUME')),
    ADD CONSTRAINT work_messages_check CHECK (
        (mode IN ('STOP', 'RESUME') AND content = '' AND attachment_set_id IS NULL)
        OR (mode NOT IN ('STOP', 'RESUME') AND (content <> '' OR attachment_set_id IS NOT NULL))
    );

ALTER TABLE control_plane.work_message_deliveries DROP CONSTRAINT work_message_deliveries_state_check;
ALTER TABLE control_plane.work_message_deliveries DROP CONSTRAINT work_message_deliveries_reason_check;
ALTER TABLE control_plane.work_message_deliveries
    ADD COLUMN recovery_run_ref text NOT NULL DEFAULT '' CHECK (
        recovery_run_ref = '' OR recovery_run_ref ~ '^run_[A-Za-z0-9_-]{8,89}$'
    ),
    ADD CONSTRAINT work_message_deliveries_state_check CHECK (
        state IN ('ACCEPTED', 'WAIT_STEP', 'WAIT_TASK', 'DELIVERED', 'FAILED', 'CANCEL_PENDING', 'CANCELLED', 'STOPPED', 'RESUMED')
    ),
    ADD CONSTRAINT work_message_deliveries_reason_check CHECK (reason IN (
        '', 'SESSION_REQUIRES_CONTINUATION', 'DELIVERY_UNAVAILABLE', 'ACCESS_REVOKED',
        'ATTACHMENT_ACCESS_DENIED', 'ATTACHMENT_SESSION_UNAVAILABLE', 'ATTACHMENT_FORMAT_UNSUPPORTED',
        'SESSION_NOT_PAUSED', 'SESSION_NOT_RESUMABLE', 'SESSION_STOP_PENDING', 'SESSION_NO_PENDING_DELIVERY'
    ));

GRANT UPDATE (recovery_run_ref) ON control_plane.work_message_deliveries TO control_plane_runtime;

RESET ROLE;

-- +goose Down
-- +goose StatementBegin
DO $work_message_resume_forward_only$
BEGIN
    RAISE EXCEPTION 'Work message resume migration is forward-only after a session is resumed';
END $work_message_resume_forward_only$;
-- +goose StatementEnd
