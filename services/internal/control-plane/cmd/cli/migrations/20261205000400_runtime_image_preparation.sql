-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout = '8s';
SET LOCAL statement_timeout = '30s';

CREATE TABLE control_plane.runtime_image_preparations (
    ref text PRIMARY KEY CHECK (ref ~ '^rip_[A-Za-z0-9_-]{8,89}$'),
    organization_id uuid NOT NULL REFERENCES control_plane.organizations(id),
    node_id uuid NOT NULL REFERENCES control_plane.run_nodes(id) ON DELETE CASCADE,
    execution_attempt integer NOT NULL CHECK (execution_attempt > 0),
    execution_generation bigint NOT NULL CHECK (execution_generation > 0),
    attempt integer NOT NULL CHECK (attempt BETWEEN 1 AND 3),
    state text NOT NULL CHECK (state IN ('OPEN','REPLACED','HANDOFF','FAILED','CANCELLED')),
    work jsonb NOT NULL CHECK (jsonb_typeof(work) = 'object' AND octet_length(work::text) <= 4608),
    deadline_at timestamptz NOT NULL,
    workload_instance text NOT NULL CHECK (octet_length(workload_instance) <= 80),
    fence_sha256 text NOT NULL CHECK (fence_sha256 = '' OR fence_sha256 ~ '^[0-9a-f]{64}$'),
    claim_expires_at timestamptz,
    observed jsonb CHECK (observed IS NULL OR (jsonb_typeof(observed) = 'object' AND octet_length(observed::text) <= 4608)),
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CHECK ((state = 'OPEN') = (workload_instance <> '' AND fence_sha256 <> '' AND claim_expires_at IS NOT NULL)),
    CHECK (state <> 'HANDOFF' OR (observed IS NOT NULL AND NOT observed ? 'failure')),
    CHECK (claim_expires_at <= deadline_at),
    UNIQUE (organization_id,node_id,execution_generation,attempt)
);

CREATE UNIQUE INDEX runtime_image_preparations_open
    ON control_plane.runtime_image_preparations (organization_id,node_id) WHERE state = 'OPEN';

-- Владелец отменяет допуск в той же транзакции с переходом узла из очереди.
-- При успешной выдаче аренды подготовка уже закрыта с точной квитанцией.
-- +goose StatementBegin
CREATE FUNCTION control_plane.close_queued_runtime_image_preparation() RETURNS trigger
LANGUAGE plpgsql SET search_path = pg_catalog, control_plane AS $$
BEGIN
    UPDATE control_plane.runtime_image_preparations
    SET state = 'CANCELLED', workload_instance = '', fence_sha256 = '', claim_expires_at = NULL,
        updated_at = clock_timestamp()
    WHERE organization_id = NEW.organization_id AND node_id = NEW.id AND state = 'OPEN';
    RETURN NULL;
END
$$;
-- +goose StatementEnd
CREATE TRIGGER close_queued_runtime_image_preparation
AFTER UPDATE OF state ON control_plane.run_nodes FOR EACH ROW
WHEN (OLD.state = 'QUEUED' AND NEW.state IS DISTINCT FROM OLD.state)
EXECUTE FUNCTION control_plane.close_queued_runtime_image_preparation();

REVOKE ALL ON FUNCTION control_plane.close_queued_runtime_image_preparation() FROM PUBLIC;
REVOKE UPDATE, DELETE ON control_plane.runtime_image_preparations FROM control_plane_runtime;
GRANT SELECT, INSERT ON control_plane.runtime_image_preparations TO control_plane_runtime;
GRANT UPDATE (state, workload_instance, fence_sha256, claim_expires_at, observed, updated_at)
    ON control_plane.runtime_image_preparations TO control_plane_runtime;
RESET ROLE;

-- +goose Down
SET ROLE control_plane_owner;
DROP TRIGGER close_queued_runtime_image_preparation ON control_plane.run_nodes;
DROP FUNCTION control_plane.close_queued_runtime_image_preparation();
DROP TABLE control_plane.runtime_image_preparations;
RESET ROLE;
