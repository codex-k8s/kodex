-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout = '8s';
SET LOCAL statement_timeout = '30s';

INSERT INTO control_plane.permission_registry
    (permission_key, name_key, description_key, risk, allowed_scopes, resource_kinds, owner_condition_supported)
VALUES ('provider.route.approve', 'i18n:PERMISSION_PROVIDER_ROUTE_APPROVE_NAME',
        'i18n:PERMISSION_PROVIDER_ROUTE_APPROVE_DESCRIPTION', 'APPROVE', ARRAY['ORGANIZATION'], ARRAY['ORGANIZATION'], false);

-- Это свидетельство проверки, а состояние заявки остаётся только в model_provider_route_registrations.
-- Полный план хранится в приватном каталоге установщика. Контрольной плоскости недоступны запись
-- свидетельства и произвольная смена идентификаторов установки.
CREATE TABLE control_plane.provider_route_reviews (
    request_id uuid PRIMARY KEY REFERENCES control_plane.model_provider_route_registrations(id),
    request_version bigint NOT NULL CHECK (request_version > 0),
    registration_sha256 text NOT NULL CHECK (registration_sha256 ~ '^[0-9a-f]{64}$'),
    step text NOT NULL CHECK (step IN ('CHECKING','VERIFIED','CHECK_FAILED','CATALOG','EGRESS','BROKER','CONTROL_PLANE','VERIFYING','RECOVERY_REQUIRED')),
    plan_sha256 text CHECK (plan_sha256 ~ '^[0-9a-f]{64}$'),
    catalog_sha256 text CHECK (catalog_sha256 ~ '^[0-9a-f]{64}$'),
    cluster_uid uuid,
    namespace_uid uuid,
    expires_at timestamptz,
    replay boolean NOT NULL DEFAULT false,
    addresses text[] NOT NULL DEFAULT '{}' CHECK (cardinality(addresses) <= 32 AND array_position(addresses,NULL) IS NULL),
    problem text NOT NULL DEFAULT '' CHECK (problem IN ('','DNS_FAILED','TLS_FAILED','ADDRESS_DENIED','CATALOG_CONFLICT','TARGET_CHANGED','COMPONENT_UNAVAILABLE')),
    CHECK (step IN ('CHECKING','CHECK_FAILED') OR
        (plan_sha256 IS NOT NULL AND catalog_sha256 IS NOT NULL AND cluster_uid IS NOT NULL
         AND namespace_uid IS NOT NULL AND expires_at IS NOT NULL AND cardinality(addresses) > 0))
);
REVOKE ALL ON control_plane.provider_route_reviews FROM PUBLIC, control_plane_runtime;

ALTER TABLE control_plane.model_provider_route_registrations
    ADD COLUMN decided_by uuid REFERENCES control_plane.subjects(id),
    ADD COLUMN decline_reason text CHECK (decline_reason IN ('NETWORK_POLICY','UNSUPPORTED_MODELS','DUPLICATE_ROUTE','BUSINESS_POLICY')),
    ADD CONSTRAINT provider_route_registration_decision CHECK (
      (decline_reason IS NULL OR (state = 'DECLINED' AND decided_by IS NOT NULL))
      AND (decided_by IS NULL OR state IN ('DECLINED','APPROVED','APPLYING','PUBLISHED','RECONCILIATION_REQUIRED'))
    );

CREATE VIEW control_plane.provider_route_review_status WITH (security_barrier=true) AS
SELECT r.organization_id, r.ref, r.provider_id, r.registration_sha256, r.state, r.version,
       r.problem_code, r.submitted_at, r.updated_at,
       CASE
         WHEN r.state = 'SUBMITTED' THEN
           CASE WHEN v.step = 'VERIFIED' AND v.expires_at <= statement_timestamp() THEN 'WAITING'
                WHEN v.step IN ('CHECKING','VERIFIED','CHECK_FAILED') THEN v.step ELSE 'WAITING' END
         WHEN r.state = 'APPLYING' THEN
           CASE WHEN v.step IN ('CATALOG','EGRESS','BROKER','CONTROL_PLANE','VERIFYING','RECOVERY_REQUIRED')
             THEN v.step ELSE 'CATALOG' END
         WHEN r.state = 'RECONCILIATION_REQUIRED' THEN 'RECOVERY_REQUIRED'
         ELSE r.state
       END AS step,
       public_fields.document->>'base_url' AS base_url, public_fields.document->>'api' AS protocol,
       ARRAY(SELECT item->>'id' FROM jsonb_array_elements(public_fields.document->'models') item) AS model_ids,
       CASE WHEN r.state = 'SUBMITTED' AND v.step = 'VERIFIED' AND v.expires_at > statement_timestamp() THEN v.addresses END AS addresses,
       CASE WHEN r.state = 'SUBMITTED' AND v.step = 'VERIFIED' AND v.expires_at > statement_timestamp() THEN v.plan_sha256 END AS plan_sha256,
       CASE WHEN r.state = 'SUBMITTED' AND v.step = 'VERIFIED' AND v.expires_at > statement_timestamp() THEN v.expires_at END AS expires_at,
       CASE WHEN r.state='DECLINED' THEN r.decline_reason
            WHEN r.state IN ('SUBMITTED','APPLYING','RECONCILIATION_REQUIRED') THEN v.problem END AS reason_code
FROM control_plane.model_provider_route_registrations r
CROSS JOIN LATERAL (SELECT convert_from(r.registration, 'UTF8')::jsonb AS document) public_fields
LEFT JOIN control_plane.provider_route_reviews v ON v.request_id = r.id AND v.registration_sha256 = r.registration_sha256
 AND ((r.state = 'SUBMITTED' AND r.version = v.request_version) OR r.plan_sha256 = v.plan_sha256);
REVOKE ALL ON control_plane.provider_route_review_status FROM PUBLIC;
GRANT SELECT ON control_plane.provider_route_review_status TO control_plane_runtime;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION control_plane.guard_model_provider_route_registration()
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
       OR (OLD.plan_sha256 IS NOT NULL AND NEW.state <> 'SUBMITTED' AND
           ROW(NEW.plan_sha256, NEW.catalog_sha256, NEW.cluster_uid, NEW.namespace_uid)
             IS DISTINCT FROM ROW(OLD.plan_sha256, OLD.catalog_sha256, OLD.cluster_uid, OLD.namespace_uid))
       OR (NEW.state NOT IN ('SUBMITTED', 'CANCELLED') AND SESSION_USER <> 'postgres'
           AND NOT (CURRENT_USER = 'control_plane_owner' AND OLD.state='SUBMITTED'
                    AND NEW.state IN ('APPROVED','DECLINED') AND NEW.decided_by IS NOT NULL))
       OR (OLD.decided_by IS NOT NULL AND NEW.state <> 'SUBMITTED' AND ROW(OLD.decided_by,OLD.decline_reason)
             IS DISTINCT FROM ROW(NEW.decided_by,NEW.decline_reason))
       OR NEW.version <> OLD.version + 1 OR NEW.updated_at < OLD.updated_at
       OR NOT (
           (OLD.state = 'SUBMITTED' AND NEW.state IN ('CANCELLED', 'APPROVED', 'DECLINED'))
           OR (OLD.state = 'APPROVED' AND NEW.state = 'APPLYING')
           OR (OLD.state = 'APPROVED' AND NEW.state = 'SUBMITTED' AND SESSION_USER='postgres'
               AND OLD.decided_by IS NOT NULL AND NEW.decided_by IS NULL)
           OR (OLD.state = 'APPLYING' AND NEW.state IN ('PUBLISHED', 'RECONCILIATION_REQUIRED'))
           OR (OLD.state = 'RECONCILIATION_REQUIRED' AND NEW.state IN ('APPLYING', 'PUBLISHED'))
       ) THEN
        RAISE EXCEPTION 'Invalid provider route registration transition' USING ERRCODE = '23514';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION control_plane.decide_provider_route(
    p_org uuid, p_actor uuid, p_ref text, p_version bigint, p_plan text, p_reason text
) RETURNS TABLE (ref text, provider_id text, registration_sha256 text, state text, version bigint,
                 problem_code text, submitted_at timestamptz, updated_at timestamptz)
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog AS $$
DECLARE
    gate control_plane.model_provider_route_registrations%ROWTYPE;
    evidence control_plane.provider_route_reviews%ROWTYPE;
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM control_plane.owner_claim_contracts claim
        JOIN control_plane.subjects actor ON actor.organization_id=claim.organization_id AND actor.active AND actor.kind='USER'
        JOIN control_plane.access_bindings binding ON binding.subject_id=actor.id AND binding.organization_id=actor.organization_id
        JOIN control_plane.application_role_versions rv ON rv.id=binding.role_version_id
        JOIN control_plane.application_roles role ON role.id=rv.role_id AND role.kind='SYSTEM' AND role.state='ACTIVE'
        WHERE claim.organization_id=p_org AND claim.stable_key='installation-owner' AND claim.state='CLAIMED'
          AND actor.id=p_actor AND binding.scope_kind='ORGANIZATION' AND binding.state='ACTIVE'
          AND (binding.valid_from IS NULL OR binding.valid_from<=clock_timestamp())
          AND (binding.valid_until IS NULL OR binding.valid_until>clock_timestamp())
          AND ((role.stable_key='OWNER' AND claim.subject_id=actor.id) OR role.stable_key='ADMINISTRATOR')
        FOR SHARE OF claim, actor, binding, role
    ) THEN
        RAISE EXCEPTION 'Installation authority required' USING ERRCODE='42501';
    END IF;
    SELECT r.* INTO gate FROM control_plane.model_provider_route_registrations r
      WHERE r.ref=p_ref AND r.organization_id=p_org AND r.state='SUBMITTED' AND r.version=p_version FOR UPDATE;
    IF NOT FOUND THEN RETURN; END IF;
    IF p_reason='' AND p_plan ~ '^[0-9a-f]{64}$' THEN
        SELECT v.* INTO evidence FROM control_plane.provider_route_reviews v
          WHERE v.request_id=gate.id AND v.request_version=gate.version
            AND v.registration_sha256=gate.registration_sha256 AND v.plan_sha256=p_plan
            AND v.step='VERIFIED' AND v.problem='' FOR UPDATE;
        IF NOT FOUND OR evidence.expires_at <= clock_timestamp() THEN RETURN; END IF;
    ELSIF p_plan IS DISTINCT FROM '' OR p_reason IS NULL OR p_reason NOT IN
        ('NETWORK_POLICY','UNSUPPORTED_MODELS','DUPLICATE_ROUTE','BUSINESS_POLICY') THEN
        RETURN;
    END IF;
    RETURN QUERY UPDATE control_plane.model_provider_route_registrations r SET
        state=CASE WHEN p_reason='' THEN 'APPROVED' ELSE 'DECLINED' END,
        decided_by=p_actor, decline_reason=NULLIF(p_reason,''),
        problem_code=CASE WHEN p_reason='' THEN '' ELSE 'DECLINED_BY_OPERATOR' END,
        plan_sha256=evidence.plan_sha256, catalog_sha256=evidence.catalog_sha256,
        cluster_uid=evidence.cluster_uid, namespace_uid=evidence.namespace_uid,
        updated_at=clock_timestamp(), version=r.version+1
      WHERE r.id=gate.id RETURNING r.ref,r.provider_id,r.registration_sha256,r.state,r.version,r.problem_code,r.submitted_at,r.updated_at;
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION control_plane.decide_provider_route(uuid,uuid,text,bigint,text,text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION control_plane.decide_provider_route(uuid,uuid,text,bigint,text,text) TO control_plane_runtime;
-- Установщик последовательно меняет один общий каталог. Блокировки запусков и очередей не требуются.
CREATE UNIQUE INDEX provider_route_online_publisher ON control_plane.model_provider_route_registrations ((true))
    WHERE decided_by IS NOT NULL AND state IN ('APPLYING','RECONCILIATION_REQUIRED');

-- Старые и новые реплики запускают bootstrap при старте. Нельзя открывать маршрут, пока
-- установщик не сверил все реплики. Повтор действующего маршрута не прерывает обслуживание.
-- +goose StatementBegin
CREATE FUNCTION control_plane.stage_reviewed_provider() RETURNS trigger
LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog AS $$
DECLARE
    route_key text;
BEGIN
    IF TG_TABLE_NAME='provider_definitions' THEN
        route_key := NEW.stable_key;
    ELSE
        route_key := NEW.provider;
    END IF;
    IF NEW.enabled AND EXISTS (
        SELECT 1 FROM control_plane.model_provider_route_registrations r
        LEFT JOIN control_plane.provider_route_reviews v ON v.request_id=r.id AND v.plan_sha256=r.plan_sha256
        WHERE r.decided_by IS NOT NULL AND r.state IN ('APPLYING','RECONCILIATION_REQUIRED')
          AND route_key='opencode-'||r.provider_id AND v.replay IS NOT TRUE
    ) THEN
        NEW.enabled := false;
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION control_plane.stage_reviewed_provider() FROM PUBLIC;
CREATE TRIGGER stage_reviewed_definition BEFORE INSERT OR UPDATE OF enabled ON control_plane.provider_definitions
    FOR EACH ROW EXECUTE FUNCTION control_plane.stage_reviewed_provider();
CREATE TRIGGER stage_reviewed_profile BEFORE INSERT OR UPDATE OF enabled ON control_plane.runtime_profiles
    FOR EACH ROW EXECUTE FUNCTION control_plane.stage_reviewed_provider();

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION control_plane.transition_model_provider_route_registration(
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
    witness control_plane.provider_route_reviews%ROWTYPE;
    activated bigint;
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

    IF p_action IS NULL OR p_action NOT IN ('approve', 'begin', 'reconcile', 'resume', 'publish', 'decline', 'invalidate') THEN
        RAISE EXCEPTION 'Invalid provider route registration action' USING ERRCODE = '23514';
    END IF;
    IF gate.decided_by IS NOT NULL THEN
        SELECT * INTO witness FROM control_plane.provider_route_reviews
        WHERE request_id=gate.id AND registration_sha256=gate.registration_sha256
          AND plan_sha256=gate.plan_sha256 AND catalog_sha256=gate.catalog_sha256
          AND cluster_uid=gate.cluster_uid AND namespace_uid=gate.namespace_uid FOR UPDATE;
        IF NOT FOUND OR NOT EXISTS (
            SELECT 1 FROM control_plane.installation_maintenance WHERE singleton AND NOT enabled FOR SHARE
        ) THEN
            RAISE EXCEPTION 'Reviewed publication requires a matching online installation' USING ERRCODE='23514';
        END IF;
        IF p_action='begin' AND (witness.step <> 'VERIFIED' OR witness.expires_at <= clock_timestamp()
            OR witness.request_version+1 <> gate.version
            OR witness.replay IS DISTINCT FROM EXISTS (
                SELECT 1 FROM control_plane.provider_definitions WHERE stable_key='opencode-'||gate.provider_id AND enabled
            )
        ) THEN
            RAISE EXCEPTION 'Publication must be reviewed again' USING ERRCODE='23514';
        END IF;
        IF p_action='publish' AND (witness.step <> 'VERIFYING' OR witness.problem <> ''
           OR p_descriptor->'address_cidrs' IS DISTINCT FROM to_jsonb(witness.addresses)) THEN
            RAISE EXCEPTION 'Consumer verification or route addresses missing' USING ERRCODE='23514';
        END IF;
    ELSIF p_action IN ('begin', 'resume', 'publish') AND NOT EXISTS (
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
    IF p_action IN ('begin', 'reconcile', 'resume', 'publish', 'invalidate') AND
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
        WHEN 'invalidate' THEN
            IF gate.state = 'APPROVED' AND gate.decided_by IS NOT NULL THEN
                next_state := 'SUBMITTED';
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
                  AND definition.enabled = COALESCE(witness.replay,true) AND definition.adapter_key = definition.stable_key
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

    IF gate.decided_by IS NOT NULL AND p_action='invalidate' THEN
        DELETE FROM control_plane.provider_route_reviews WHERE request_id=gate.id;
    END IF;
    UPDATE control_plane.model_provider_route_registrations
    SET decided_by = CASE WHEN p_action='invalidate' THEN NULL ELSE decided_by END,
        state = next_state, version = version + 1, updated_at = clock_timestamp(), problem_code = next_problem,
        plan_sha256 = CASE WHEN p_action='invalidate' THEN NULL WHEN p_action = 'approve' THEN p_plan_sha256 ELSE plan_sha256 END,
        catalog_sha256 = CASE WHEN p_action='invalidate' THEN NULL WHEN p_action = 'approve' THEN p_catalog_sha256 ELSE catalog_sha256 END,
        cluster_uid = CASE WHEN p_action='invalidate' THEN NULL WHEN p_action = 'approve' THEN p_cluster_uid ELSE cluster_uid END,
        namespace_uid = CASE WHEN p_action='invalidate' THEN NULL WHEN p_action = 'approve' THEN p_namespace_uid ELSE namespace_uid END
    WHERE id = gate.id RETURNING * INTO gate;

    IF p_action='publish' AND gate.decided_by IS NOT NULL AND NOT witness.replay THEN
        UPDATE control_plane.provider_definitions SET enabled=true
        WHERE stable_key='opencode-'||gate.provider_id AND NOT enabled
          AND capabilities->'modelProvider'=p_descriptor;
        IF NOT FOUND THEN
            RAISE EXCEPTION 'Staged definition missing' USING ERRCODE='23514';
        END IF;
        UPDATE control_plane.runtime_profiles profile SET enabled=true
        FROM control_plane.provider_definitions definition
        WHERE definition.stable_key='opencode-'||gate.provider_id AND profile.provider=definition.stable_key
          AND profile.runtime_revision='opencode-v1-'||left(definition.capabilities->>'configurationDigest',24)
          AND profile.model IN (SELECT item.body->>'id' FROM jsonb_array_elements(p_descriptor->'models') AS item(body))
          AND NOT profile.enabled;
        GET DIAGNOSTICS activated = ROW_COUNT;
        IF activated=0 OR activated IS DISTINCT FROM jsonb_array_length(p_descriptor->'models')::bigint THEN
            RAISE EXCEPTION 'Staged profiles do not match' USING ERRCODE='23514';
        END IF;
    END IF;

    INSERT INTO control_plane.audit_events (
        ref, organization_id, actor_id, action, resource_kind, resource_ref, outcome, safe_summary, correlation_ref
    ) VALUES (
        'aud_' || encode(public.gen_random_bytes(18), 'hex'), gate.organization_id, system_actor,
        'controlplane.installation.model_provider_registration.' || p_action, 'MODEL_PROVIDER_ROUTE_REGISTRATION',
        gate.ref, 'SUCCEEDED', 'i18n:MODEL_PROVIDER_ROUTE_INSTALLATION_TRANSITIONED', gate.ref
    );

    RETURN jsonb_build_object('ref', gate.ref, 'version', gate.version, 'state', gate.state,
                              'registrationSha256', gate.registration_sha256);
END $$;
-- +goose StatementEnd

RESET ROLE;

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
    RAISE EXCEPTION 'Provider route decisions migration is forward-only';
END $$;
-- +goose StatementEnd
