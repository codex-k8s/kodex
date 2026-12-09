-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout = '8s';
SET LOCAL statement_timeout = '30s';

ALTER TABLE control_plane.work_message_deliveries
    DROP CONSTRAINT work_message_deliveries_reason_check,
    ADD CONSTRAINT work_message_deliveries_reason_check CHECK (
        reason IN (
            '', 'SESSION_REQUIRES_CONTINUATION', 'DELIVERY_UNAVAILABLE', 'ACCESS_REVOKED',
            'ATTACHMENT_ACCESS_DENIED', 'ATTACHMENT_SESSION_UNAVAILABLE', 'ATTACHMENT_FORMAT_UNSUPPORTED',
            'SESSION_NOT_PAUSED', 'SESSION_NOT_RESUMABLE', 'SESSION_STOP_PENDING', 'SESSION_NO_PENDING_DELIVERY'
        ) OR (state = 'FAILED' AND reason = 'CANCEL_OUTCOME_UNKNOWN')
    );

RESET ROLE;

-- +goose Down
-- +goose StatementBegin
DO $work_message_cancel_outcome_forward_only$
BEGIN
    RAISE EXCEPTION 'Work message cancellation outcome migration is forward-only';
END $work_message_cancel_outcome_forward_only$;
-- +goose StatementEnd
