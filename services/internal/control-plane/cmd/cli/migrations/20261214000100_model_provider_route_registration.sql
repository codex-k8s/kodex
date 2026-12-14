-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout = '8s';
SET LOCAL statement_timeout = '30s';

CREATE TABLE control_plane.model_provider_route_registrations (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    ref text NOT NULL UNIQUE CHECK (ref ~ '^preg_[A-Za-z0-9_-]{24}$'),
    organization_id uuid NOT NULL REFERENCES control_plane.organizations(id),
    submitted_by uuid NOT NULL REFERENCES control_plane.subjects(id),
    provider_id text NOT NULL CHECK (provider_id ~ '^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$'),
    registration bytea NOT NULL CHECK (octet_length(registration) BETWEEN 1 AND 65536),
    registration_sha256 text NOT NULL CHECK (registration_sha256 ~ '^[a-f0-9]{64}$'),
    state text NOT NULL CHECK (state IN (
        'SUBMITTED', 'CANCELLED', 'APPROVED', 'APPLYING', 'PUBLISHED', 'DECLINED', 'RECONCILIATION_REQUIRED'
    )),
    version bigint NOT NULL CHECK (version > 0),
    plan_sha256 text CHECK (plan_sha256 ~ '^[a-f0-9]{64}$'),
    catalog_sha256 text CHECK (catalog_sha256 ~ '^[a-f0-9]{64}$'),
    cluster_uid uuid,
    namespace_uid uuid,
    problem_code text NOT NULL DEFAULT '' CHECK (problem_code IN (
        '', 'DECLINED_BY_OPERATOR', 'CATALOG_CHANGED', 'DEPLOYMENT_STATE_UNKNOWN', 'TLS_PROOF_FAILED'
    )),
    submitted_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CHECK (registration_sha256 = encode(public.digest(registration, 'sha256'), 'hex')),
    CHECK (updated_at >= submitted_at),
    CHECK (problem_code = '' OR state IN ('DECLINED', 'RECONCILIATION_REQUIRED')),
    CHECK (
        (state IN ('SUBMITTED', 'CANCELLED', 'DECLINED') AND
         plan_sha256 IS NULL AND catalog_sha256 IS NULL AND cluster_uid IS NULL AND namespace_uid IS NULL)
        OR
        (state IN ('APPROVED', 'APPLYING', 'RECONCILIATION_REQUIRED', 'PUBLISHED') AND
         plan_sha256 IS NOT NULL AND catalog_sha256 IS NOT NULL AND cluster_uid IS NOT NULL AND namespace_uid IS NOT NULL)
    )
);

REVOKE ALL ON control_plane.model_provider_route_registrations FROM PUBLIC;
REVOKE ALL ON control_plane.model_provider_route_registrations FROM control_plane_runtime;
GRANT SELECT (ref, organization_id, provider_id, registration_sha256, state, version, problem_code, submitted_at, updated_at)
    ON control_plane.model_provider_route_registrations TO control_plane_runtime;
GRANT INSERT (ref, organization_id, submitted_by, provider_id, registration, registration_sha256, state, version)
    ON control_plane.model_provider_route_registrations TO control_plane_runtime;
GRANT UPDATE (state, version, updated_at)
    ON control_plane.model_provider_route_registrations TO control_plane_runtime;

CREATE UNIQUE INDEX model_provider_route_registration_open
    ON control_plane.model_provider_route_registrations (organization_id, provider_id)
    WHERE state IN ('SUBMITTED', 'APPROVED', 'APPLYING', 'RECONCILIATION_REQUIRED');

CREATE INDEX model_provider_route_registration_history
    ON control_plane.model_provider_route_registrations (organization_id, updated_at DESC, ref DESC);

-- +goose StatementBegin
CREATE FUNCTION control_plane.guard_model_provider_route_registration()
RETURNS trigger LANGUAGE plpgsql SET search_path = pg_catalog AS $$
BEGIN
    IF TG_OP = 'INSERT' THEN
        IF NEW.state <> 'SUBMITTED' OR NEW.version <> 1 THEN
            RAISE EXCEPTION 'Invalid initial provider route registration state' USING ERRCODE = '23514';
        END IF;
        RETURN NEW;
    END IF;
    IF ROW(NEW.id, NEW.ref, NEW.organization_id, NEW.submitted_by, NEW.provider_id,
           NEW.registration, NEW.registration_sha256, NEW.submitted_at)
         IS DISTINCT FROM
       ROW(OLD.id, OLD.ref, OLD.organization_id, OLD.submitted_by, OLD.provider_id,
           OLD.registration, OLD.registration_sha256, OLD.submitted_at)
       OR (OLD.plan_sha256 IS NOT NULL AND
           ROW(NEW.plan_sha256, NEW.catalog_sha256, NEW.cluster_uid, NEW.namespace_uid)
             IS DISTINCT FROM ROW(OLD.plan_sha256, OLD.catalog_sha256, OLD.cluster_uid, OLD.namespace_uid))
       OR (NEW.state NOT IN ('SUBMITTED', 'CANCELLED') AND SESSION_USER <> 'postgres')
       OR NEW.version <> OLD.version + 1 OR NEW.updated_at < OLD.updated_at
       OR NOT (
           (OLD.state = 'SUBMITTED' AND NEW.state IN ('CANCELLED', 'APPROVED', 'DECLINED'))
           OR (OLD.state = 'APPROVED' AND NEW.state = 'APPLYING')
           OR (OLD.state = 'APPLYING' AND NEW.state IN ('PUBLISHED', 'RECONCILIATION_REQUIRED'))
           OR (OLD.state = 'RECONCILIATION_REQUIRED' AND NEW.state IN ('APPLYING', 'PUBLISHED'))
       ) THEN
        RAISE EXCEPTION 'Invalid provider route registration transition' USING ERRCODE = '23514';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd

CREATE TRIGGER model_provider_route_registration_guard
    BEFORE INSERT OR UPDATE ON control_plane.model_provider_route_registrations
    FOR EACH ROW EXECUTE FUNCTION control_plane.guard_model_provider_route_registration();

-- Установочный оператор использует отдельный локальный PostgreSQL transport.
-- Прикладной Control Plane получает только право создать и отозвать заявку.
-- +goose StatementBegin
CREATE FUNCTION control_plane.transition_model_provider_route_registration(
    p_ref text, p_expected_version bigint, p_registration_sha256 text, p_action text,
    p_plan_sha256 text, p_catalog_sha256 text, p_cluster_uid uuid, p_namespace_uid uuid,
    p_descriptor jsonb
) RETURNS jsonb
LANGUAGE plpgsql SECURITY INVOKER SET search_path = pg_catalog AS $$
DECLARE
    gate control_plane.model_provider_route_registrations%ROWTYPE;
    next_state text;
    next_problem text := '';
    system_actor uuid;
BEGIN
    IF SESSION_USER <> 'postgres' THEN
        RAISE EXCEPTION 'Installation operator identity is required' USING ERRCODE = '42501';
    END IF;

    SELECT request.* INTO gate FROM control_plane.model_provider_route_registrations request
    JOIN control_plane.owner_claim_contracts claim ON claim.organization_id = request.organization_id
       AND claim.stable_key = 'installation-owner' AND claim.state = 'CLAIMED'
    WHERE request.ref = p_ref FOR UPDATE OF request;
    IF NOT FOUND OR gate.version IS DISTINCT FROM p_expected_version
                 OR gate.registration_sha256 IS DISTINCT FROM p_registration_sha256 THEN
        RAISE EXCEPTION 'Provider route registration has changed' USING ERRCODE = '23514';
    END IF;

    IF p_action IS NULL OR p_action NOT IN ('approve', 'begin', 'reconcile', 'resume', 'publish', 'decline') THEN
        RAISE EXCEPTION 'Invalid provider route registration action' USING ERRCODE = '23514';
    END IF;
    IF p_action IN ('begin', 'resume', 'publish') AND NOT EXISTS (
        SELECT 1 FROM control_plane.installation_maintenance WHERE singleton AND enabled FOR SHARE
    ) THEN
        RAISE EXCEPTION 'Installation maintenance mode is required' USING ERRCODE = '23514';
    END IF;
    IF p_action <> 'decline' AND (
        p_plan_sha256 IS NULL OR p_plan_sha256 !~ '^[a-f0-9]{64}$'
        OR p_catalog_sha256 IS NULL OR p_catalog_sha256 !~ '^[a-f0-9]{64}$'
        OR p_cluster_uid IS NULL OR p_namespace_uid IS NULL
    ) THEN
        RAISE EXCEPTION 'Provider route installation pins are incomplete' USING ERRCODE = '23514';
    END IF;
    IF p_action IN ('begin', 'reconcile', 'resume', 'publish') AND
       ROW(gate.plan_sha256, gate.catalog_sha256, gate.cluster_uid, gate.namespace_uid) IS DISTINCT FROM
       ROW(p_plan_sha256, p_catalog_sha256, p_cluster_uid, p_namespace_uid) THEN
        RAISE EXCEPTION 'Provider route installation pins have changed' USING ERRCODE = '23514';
    END IF;
    IF p_action <> 'publish' AND p_descriptor IS NOT NULL THEN
        RAISE EXCEPTION 'Unexpected provider descriptor' USING ERRCODE = '23514';
    END IF;

    CASE p_action
        WHEN 'approve' THEN
            IF gate.state = 'SUBMITTED' THEN
                next_state := 'APPROVED';
            END IF;
        WHEN 'decline' THEN
            IF gate.state = 'SUBMITTED' THEN
                next_state := 'DECLINED';
                next_problem := 'DECLINED_BY_OPERATOR';
            END IF;
        WHEN 'begin' THEN
            IF gate.state = 'APPROVED' THEN
                next_state := 'APPLYING';
            END IF;
        WHEN 'reconcile' THEN
            IF gate.state = 'APPLYING' THEN
                next_state := 'RECONCILIATION_REQUIRED';
                next_problem := 'DEPLOYMENT_STATE_UNKNOWN';
            END IF;
        WHEN 'resume' THEN
            IF gate.state = 'RECONCILIATION_REQUIRED' THEN
                next_state := 'APPLYING';
            END IF;
        WHEN 'publish' THEN
            IF gate.state IN ('APPLYING', 'RECONCILIATION_REQUIRED') AND EXISTS (
                SELECT 1 FROM control_plane.provider_definitions definition
                WHERE definition.stable_key = 'opencode-' || gate.provider_id
                  AND definition.enabled AND definition.adapter_key = definition.stable_key
                  AND definition.capabilities->>'managedBy' = 'git'
                  AND definition.capabilities->'modelProvider' = p_descriptor
                FOR SHARE
            ) THEN
                next_state := 'PUBLISHED';
            END IF;
    END CASE;
    IF next_state IS NULL THEN
        RAISE EXCEPTION 'Provider route registration transition is unavailable' USING ERRCODE = '23514';
    END IF;

    SELECT subject.id INTO system_actor FROM control_plane.subjects subject
    WHERE subject.ref = 'sys_platform' AND subject.organization_id = gate.organization_id
      AND subject.kind = 'SERVICE' AND subject.active;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'Installation audit identity is unavailable' USING ERRCODE = '23514';
    END IF;

    UPDATE control_plane.model_provider_route_registrations
    SET state = next_state, version = version + 1, updated_at = clock_timestamp(), problem_code = next_problem,
        plan_sha256 = CASE WHEN p_action = 'approve' THEN p_plan_sha256 ELSE plan_sha256 END,
        catalog_sha256 = CASE WHEN p_action = 'approve' THEN p_catalog_sha256 ELSE catalog_sha256 END,
        cluster_uid = CASE WHEN p_action = 'approve' THEN p_cluster_uid ELSE cluster_uid END,
        namespace_uid = CASE WHEN p_action = 'approve' THEN p_namespace_uid ELSE namespace_uid END
    WHERE id = gate.id RETURNING * INTO gate;

    INSERT INTO control_plane.audit_events (
        ref, organization_id, actor_id, action, resource_kind, resource_ref, outcome, safe_summary, correlation_ref
    ) VALUES (
        'aud_' || encode(public.gen_random_bytes(18), 'hex'), gate.organization_id, system_actor,
        'controlplane.installation.model_provider_registration.' || p_action, 'MODEL_PROVIDER_ROUTE_REGISTRATION',
        gate.ref, 'SUCCEEDED', 'i18n:MODEL_PROVIDER_ROUTE_INSTALLATION_' || upper(p_action), gate.ref
    );

    RETURN jsonb_build_object('ref', gate.ref, 'version', gate.version, 'state', gate.state,
                              'registrationSha256', gate.registration_sha256);
END $$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION control_plane.transition_model_provider_route_registration(
    text, bigint, text, text, text, text, uuid, uuid, jsonb
) FROM PUBLIC;

RESET ROLE;

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
    RAISE EXCEPTION 'Model provider route registration migration is forward-only';
END $$;
-- +goose StatementEnd
