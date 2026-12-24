-- +goose Up
SET LOCAL lock_timeout = '5s';
SET LOCAL statement_timeout = '60s';
SET LOCAL ROLE control_plane_owner;

ALTER TABLE control_plane.provider_account_verifications
    DROP CONSTRAINT provider_account_verifications_safe_reason_check,
    ADD CONSTRAINT provider_account_verifications_safe_reason_check CHECK (safe_reason IN (
        'VERIFICATION_PENDING', 'CREDENTIAL_REACHABILITY_VERIFIED',
        'CREDENTIAL_VERIFICATION_FAILED', 'VERIFICATION_SOURCE_CHANGED',
        'MODEL_PROBE_VERIFIED', 'MODEL_PROBE_FAILED') OR
        (state = 'FAILED' AND probe_model_id <> '' AND safe_reason IN (
            'MODEL_PROBE_BUDGET', 'MODEL_PROBE_TIMEOUT', 'MODEL_PROBE_INVALID_REPLY',
            'MODEL_PROBE_AUTHORIZATION_REJECTED', 'MODEL_PROBE_UNAVAILABLE')));

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
    RAISE EXCEPTION 'Model probe diagnostics migration is forward-only';
END $$;
-- +goose StatementEnd
