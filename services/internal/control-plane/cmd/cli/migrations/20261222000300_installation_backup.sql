-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '20s';

-- Исполнитель предлагает ровно один источник. Входные данные от браузера не содержат путей или адресов.
CREATE TABLE control_plane.installation_backup (
    organization_id uuid PRIMARY KEY REFERENCES control_plane.organizations(id),
    target_sha256 text NOT NULL CHECK (target_sha256 ~ '^[0-9a-f]{64}$'),
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    offered_until timestamptz NOT NULL,
    step text NOT NULL DEFAULT 'READY' CHECK (step IN
        ('READY','REQUESTED','CREATING','VERIFYING','TESTING','SUCCEEDED','FAILED','UNCONFIRMED')),
    operation_id text UNIQUE CHECK (operation_id ~ '^[0-9a-f]{64}$'),
    operation_kind text CHECK (operation_kind IN ('CREATE','CREATE_AND_TEST')),
    requested_by uuid REFERENCES control_plane.subjects(id),
    binding_id uuid REFERENCES control_plane.access_bindings(id),
    binding_version bigint,
    claim_version bigint,
    expires_at timestamptz,
    archive_sha256 text CHECK (archive_sha256 ~ '^[0-9a-f]{64}$'),
    archive_bytes bigint CHECK (archive_bytes > 5 AND archive_bytes <= 2147483648),
    problem text NOT NULL DEFAULT '' CHECK (problem IN
        ('','AUTHORITY_EXPIRED','TARGET_CHANGED','STORAGE_LOW','RECEIPT_REQUIRED','TRIAL_FAILED','SERVICE_UNAVAILABLE')),
    updated_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    CHECK (num_nonnulls(operation_id,operation_kind,requested_by,binding_id,binding_version,claim_version,expires_at)
        = CASE WHEN step='READY' THEN 0 ELSE 7 END),
    CHECK ((step IN ('FAILED','UNCONFIRMED')) = (problem <> '')),
    CHECK (step <> 'TESTING' OR operation_kind = 'CREATE_AND_TEST'),
    CHECK (num_nonnulls(archive_sha256,archive_bytes) = CASE WHEN step='SUCCEEDED' THEN 2 ELSE 0 END)
);
REVOKE ALL ON control_plane.installation_backup FROM PUBLIC, control_plane_runtime;
GRANT SELECT (organization_id, target_sha256, version, offered_until, step, operation_kind,
              archive_sha256, archive_bytes, problem, updated_at)
    ON control_plane.installation_backup TO control_plane_runtime;

-- Повторная проверка точного назначения владельца выполняется также при каждом шаге исполнителя.
CREATE VIEW control_plane.installation_backup_owners WITH (security_barrier=true) AS
SELECT claim.organization_id, actor.id AS actor_id, binding.id AS binding_id,
       binding.version AS binding_version, claim.version AS claim_version
FROM control_plane.owner_claim_contracts claim
JOIN control_plane.subjects actor ON actor.organization_id=claim.organization_id AND actor.id=claim.subject_id
JOIN control_plane.access_bindings binding ON binding.subject_id=actor.id AND binding.organization_id=actor.organization_id
JOIN control_plane.application_role_versions rv ON rv.id=binding.role_version_id
JOIN control_plane.application_roles role ON role.id=rv.role_id AND role.organization_id=claim.organization_id
WHERE claim.stable_key='installation-owner' AND claim.state='CLAIMED' AND actor.active AND actor.kind='USER'
  AND binding.scope_kind='ORGANIZATION' AND binding.subject_kind='USER' AND binding.state='ACTIVE'
  AND (binding.valid_from IS NULL OR binding.valid_from<=clock_timestamp())
  AND (binding.valid_until IS NULL OR binding.valid_until>clock_timestamp())
  AND role.kind='SYSTEM' AND role.state='ACTIVE' AND role.stable_key='OWNER';
REVOKE ALL ON control_plane.installation_backup_owners FROM PUBLIC, control_plane_runtime;

-- +goose StatementBegin
CREATE FUNCTION control_plane.request_installation_backup(
    p_org uuid, p_actor uuid, p_version bigint, p_target text, p_kind text
) RETURNS bigint LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog AS $$
DECLARE
    owner_grant control_plane.installation_backup_owners%ROWTYPE;
    next_version bigint;
BEGIN
    IF p_kind IS NULL OR p_kind NOT IN ('CREATE','CREATE_AND_TEST') OR p_target IS NULL OR
       p_target !~ '^[0-9a-f]{64}$' THEN
        RAISE EXCEPTION 'Invalid backup request' USING ERRCODE='22023';
    END IF;
    PERFORM 1 FROM control_plane.installation_backup
      WHERE organization_id=p_org FOR UPDATE;
    SELECT * INTO owner_grant FROM control_plane.installation_backup_owners
      WHERE organization_id=p_org AND actor_id=p_actor ORDER BY binding_id LIMIT 1 FOR SHARE;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'Installation owner required' USING ERRCODE='42501';
    END IF;
    UPDATE control_plane.installation_backup SET
        step='REQUESTED', version=version+1, operation_kind=p_kind,
        operation_id=encode(public.digest(gen_random_uuid()::text, 'sha256'),'hex'),
        requested_by=p_actor, binding_id=owner_grant.binding_id, binding_version=owner_grant.binding_version,
        claim_version=owner_grant.claim_version, expires_at=clock_timestamp()+interval '2 minutes',
        archive_sha256=NULL, archive_bytes=NULL, problem='', updated_at=clock_timestamp()
      WHERE organization_id=p_org AND version=p_version AND target_sha256=p_target
        AND step IN ('READY','SUCCEEDED','FAILED') AND offered_until>clock_timestamp()
      RETURNING version INTO next_version;
    RETURN next_version;
END $$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION control_plane.request_installation_backup(uuid,uuid,bigint,text,text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION control_plane.request_installation_backup(uuid,uuid,bigint,text,text) TO control_plane_runtime;
RESET ROLE;

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
    RAISE EXCEPTION 'Installation backup migration is forward-only';
END $$;
-- +goose StatementEnd
