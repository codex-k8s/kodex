-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout = '8s';
SET LOCAL statement_timeout = '30s';

-- Номер попытки расходуется на смену ноды либо входа. Приостановленные
-- физические проверки сохраняют неизменный снимок и собственный идентификатор.
-- +goose StatementBegin
DO $$
DECLARE
    previous_name name;
BEGIN
    SELECT conname INTO STRICT previous_name
    FROM pg_constraint
    WHERE conrelid = 'control_plane.runtime_image_preparations'::regclass
      AND contype = 'u'
      AND pg_get_constraintdef(oid) = 'UNIQUE (organization_id, node_id, execution_generation, attempt)';
    EXECUTE format('ALTER TABLE control_plane.runtime_image_preparations DROP CONSTRAINT %I', previous_name);
END $$;
-- +goose StatementEnd

ALTER TABLE control_plane.runtime_image_preparations
    DROP CONSTRAINT runtime_image_preparations_state_check,
    ADD CONSTRAINT runtime_image_preparations_state_check
        CHECK (state IN ('OPEN','REPLACED','HANDOFF','FAILED','CANCELLED','SUSPENDED')),
    ADD CONSTRAINT runtime_image_preparations_paused_check
        CHECK (state <> 'SUSPENDED' OR (
            workload_instance = '' AND fence_sha256 = '' AND claim_expires_at IS NULL
            AND observed IS NULL AND updated_at < deadline_at
        ));

CREATE UNIQUE INDEX runtime_image_preparations_active_attempt
    ON control_plane.runtime_image_preparations (organization_id, node_id, execution_generation, attempt)
    WHERE state <> 'SUSPENDED';

CREATE INDEX runtime_image_preparations_paused_history
    ON control_plane.runtime_image_preparations (organization_id, node_id, execution_generation, attempt DESC, updated_at DESC)
    WHERE state = 'SUSPENDED';

RESET ROLE;

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
    RAISE EXCEPTION 'Runtime preparation suspension is forward-only';
END $$;
-- +goose StatementEnd
