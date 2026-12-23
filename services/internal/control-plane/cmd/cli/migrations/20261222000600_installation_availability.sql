-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '20s';

-- Порядок исходных интервалов закреплён в portable_availability.COMPONENTS.
-- Подтверждение может только увеличить интервал до 10 секунд.
CREATE TABLE control_plane.installation_availability (
    organization_id uuid PRIMARY KEY REFERENCES control_plane.organizations(id),
    target_sha256 text NOT NULL CHECK (target_sha256 ~ '^[0-9a-f]{64}$'),
    plan_sha256 text NOT NULL CHECK (plan_sha256 ~ '^[0-9a-f]{64}$'),
    intervals integer[] NOT NULL CHECK (array_ndims(intervals)=1 AND array_lower(intervals,1)=1
        AND cardinality(intervals)=5 AND array_position(intervals,NULL) IS NULL
        AND 0<=ALL(intervals) AND 10>ANY(intervals)),
    version bigint NOT NULL DEFAULT 1 CHECK (version>0),
    offered_until timestamptz NOT NULL,
    step text NOT NULL DEFAULT 'READY' CHECK (step IN ('READY','REQUESTED','APPLYING','SUCCEEDED','FAILED')),
    verified integer NOT NULL DEFAULT 0 CHECK (verified BETWEEN 0 AND 5),
    checking boolean NOT NULL DEFAULT false,
    operation_id text UNIQUE CHECK (operation_id ~ '^[0-9a-f]{64}$'),
    requested_by uuid REFERENCES control_plane.subjects(id),
    binding_id uuid REFERENCES control_plane.access_bindings(id),
    binding_version bigint,
    claim_version bigint,
    expires_at timestamptz,
    problem text NOT NULL DEFAULT '' CHECK (problem IN
        ('','AUTHORITY_EXPIRED','TARGET_CHANGED','SERVICE_UNAVAILABLE','RECEIPT_REQUIRED')),
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CHECK (num_nonnulls(operation_id,requested_by,binding_id,binding_version,claim_version,expires_at)
        = CASE WHEN step='READY' THEN 0 ELSE 6 END),
    CHECK ((step='FAILED') = (problem<>'')),
    CHECK (NOT checking OR step IN ('APPLYING','FAILED')),
    CHECK (step NOT IN ('READY','REQUESTED') OR verified=0),
    CHECK (step<>'SUCCEEDED' OR verified>0)
);
REVOKE ALL ON control_plane.installation_availability FROM PUBLIC, control_plane_runtime;
GRANT SELECT ON control_plane.installation_availability TO control_plane_runtime;

-- +goose StatementBegin
CREATE FUNCTION control_plane.request_installation_availability(
    p_org uuid, p_actor uuid, p_version bigint, p_plan text
) RETURNS bigint LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog AS $$
DECLARE
    owner_grant control_plane.installation_backup_owners%ROWTYPE;
    next_version bigint;
BEGIN
    PERFORM 1 FROM control_plane.installation_availability WHERE organization_id=p_org FOR UPDATE;
    SELECT * INTO owner_grant FROM control_plane.installation_backup_owners
      WHERE organization_id=p_org AND actor_id=p_actor ORDER BY binding_id LIMIT 1 FOR SHARE;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'Installation owner required' USING ERRCODE='42501';
    END IF;
    UPDATE control_plane.installation_availability SET
        step='REQUESTED', version=version+1,
        operation_id=encode(public.digest(gen_random_uuid()::text, 'sha256'),'hex'),
        requested_by=p_actor, binding_id=owner_grant.binding_id, binding_version=owner_grant.binding_version,
        claim_version=owner_grant.claim_version, expires_at=clock_timestamp()+interval '2 minutes',
        verified=0, checking=false, problem='', updated_at=clock_timestamp()
      WHERE organization_id=p_org AND version=p_version AND plan_sha256=p_plan
        AND step IN ('READY','FAILED') AND offered_until>clock_timestamp()
      RETURNING version INTO next_version;
    RETURN next_version;
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION control_plane.request_installation_availability(uuid,uuid,bigint,text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION control_plane.request_installation_availability(uuid,uuid,bigint,text) TO control_plane_runtime;
RESET ROLE;

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
    RAISE EXCEPTION 'Installation availability migration is forward-only';
END $$;
-- +goose StatementEnd
