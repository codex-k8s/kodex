-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout = '2s';
SET LOCAL statement_timeout = '20s';

-- Сохраняем исходную операцию при повторных пробах. Старый исполнитель не предлагает эту возможность.
ALTER TABLE control_plane.installation_backup
    ADD COLUMN source_operation_id text,
    ADD COLUMN rehearsal_until timestamptz,
    DROP CONSTRAINT installation_backup_operation_kind_check,
    DROP CONSTRAINT installation_backup_check2,
    DROP CONSTRAINT installation_backup_check3,
    ADD CONSTRAINT backup_action CHECK (operation_kind IN ('CREATE','CREATE_AND_TEST','TEST_LATEST')),
    ADD CONSTRAINT backup_trial CHECK (step <> 'TESTING' OR operation_kind IN ('CREATE_AND_TEST','TEST_LATEST')),
    ADD CONSTRAINT backup_archive CHECK (num_nonnulls(archive_sha256,archive_bytes) =
        CASE WHEN step='SUCCEEDED' OR operation_kind='TEST_LATEST' THEN 2 ELSE 0 END),
    ADD CONSTRAINT backup_source CHECK (CASE WHEN operation_kind='TEST_LATEST'
        THEN source_operation_id IS NOT NULL AND source_operation_id ~ '^[0-9a-f]{64}$'
             AND source_operation_id <> operation_id AND step <> 'CREATING'
        ELSE source_operation_id IS NULL END);
GRANT SELECT (rehearsal_until) ON control_plane.installation_backup TO control_plane_runtime;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION control_plane.request_installation_backup(
    p_org uuid, p_actor uuid, p_version bigint, p_target text, p_kind text
) RETURNS bigint LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog AS $$
DECLARE
    owner_grant control_plane.installation_backup_owners%ROWTYPE;
    next_version bigint;
BEGIN
    IF p_kind IS NULL OR p_kind NOT IN ('CREATE','CREATE_AND_TEST','TEST_LATEST') OR p_target IS NULL OR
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
        source_operation_id=CASE WHEN p_kind='TEST_LATEST' THEN coalesce(source_operation_id,operation_id) END,
        archive_sha256=CASE WHEN p_kind='TEST_LATEST' THEN archive_sha256 END,
        archive_bytes=CASE WHEN p_kind='TEST_LATEST' THEN archive_bytes END,
        problem='', updated_at=clock_timestamp()
      WHERE organization_id=p_org AND version=p_version AND target_sha256=p_target
        AND step IN ('READY','SUCCEEDED','FAILED') AND offered_until>clock_timestamp()
        AND (p_kind<>'TEST_LATEST' OR (rehearsal_until>clock_timestamp()
             AND (step='SUCCEEDED' OR (step='FAILED' AND operation_kind='TEST_LATEST'))))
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
    RAISE EXCEPTION 'Installation backup rehearsal migration is forward-only';
END $$;
-- +goose StatementEnd
