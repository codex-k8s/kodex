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
       OR (OLD.plan_sha256 IS NOT NULL AND
           ROW(NEW.plan_sha256, NEW.catalog_sha256, NEW.cluster_uid, NEW.namespace_uid)
             IS DISTINCT FROM ROW(OLD.plan_sha256, OLD.catalog_sha256, OLD.cluster_uid, OLD.namespace_uid))
       OR (NEW.state NOT IN ('SUBMITTED', 'CANCELLED') AND SESSION_USER <> 'postgres'
           AND NOT (CURRENT_USER = 'control_plane_owner' AND OLD.state='SUBMITTED'
                    AND NEW.state IN ('APPROVED','DECLINED') AND NEW.decided_by IS NOT NULL))
       OR (OLD.decided_by IS NOT NULL AND ROW(OLD.decided_by,OLD.decline_reason)
             IS DISTINCT FROM ROW(NEW.decided_by,NEW.decline_reason))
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
RESET ROLE;

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
    RAISE EXCEPTION 'Provider route decisions migration is forward-only';
END $$;
-- +goose StatementEnd
