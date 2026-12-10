BEGIN;

DO $$
DECLARE
    predicate text;
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_proc p JOIN pg_language l ON l.oid = p.prolang
        WHERE p.oid = 'control_plane.session_workspace_snapshot_failed(uuid,uuid,uuid)'::regprocedure
          AND l.lanname = 'sql' AND p.provolatile = 's' AND NOT p.prosecdef AND NOT p.proisstrict
          AND p.prorettype = 'boolean'::regtype AND p.proowner = 'control_plane_owner'::regrole
          AND p.proconfig = ARRAY['search_path=pg_catalog']
          AND EXISTS (
              SELECT 1 FROM aclexplode(p.proacl) a
              WHERE a.grantee = 'control_plane_runtime'::regrole AND a.privilege_type = 'EXECUTE'
                AND NOT a.is_grantable AND a.grantor = p.proowner
          )
          AND NOT EXISTS (
              SELECT 1 FROM aclexplode(p.proacl) a
              WHERE a.grantee NOT IN (p.proowner, 'control_plane_runtime'::regrole)
                 OR a.grantee = 'control_plane_runtime'::regrole AND a.is_grantable
          )
    ) THEN
        RAISE EXCEPTION 'Unexpected workspace snapshot failure function authority';
    END IF;

    SELECT pg_get_expr(c.conbin, c.conrelid) INTO STRICT predicate FROM pg_constraint c
    WHERE c.conrelid = 'control_plane.work_message_deliveries'::regclass
      AND c.conname = 'work_message_deliveries_reason_check'
      AND c.contype = 'c' AND c.convalidated AND c.conenforced;
    -- Проверяем фактический CHECK на значениях состояний без записи в журнал доставок.
    EXECUTE format('CREATE TEMP TABLE delivery_reason_fixture (state text, reason text, CHECK (%s))', predicate);
    INSERT INTO delivery_reason_fixture VALUES
        ('FAILED', 'WORKSPACE_SNAPSHOT_FAILED'), ('FAILED', 'CANCEL_OUTCOME_UNKNOWN'),
        ('ACCEPTED', ''), ('CANCELLED', 'SESSION_NOT_PAUSED');
    BEGIN
        INSERT INTO delivery_reason_fixture VALUES ('ACCEPTED', 'WORKSPACE_SNAPSHOT_FAILED');
        RAISE EXCEPTION 'Workspace snapshot failure admitted outside FAILED delivery';
    EXCEPTION WHEN check_violation THEN
        NULL;
    END;
    BEGIN
        INSERT INTO delivery_reason_fixture VALUES ('CANCELLED', 'CANCEL_OUTCOME_UNKNOWN');
        RAISE EXCEPTION 'Cancellation outcome admitted outside FAILED delivery';
    EXCEPTION WHEN check_violation THEN
        NULL;
    END;
END $$;

SET LOCAL ROLE control_plane_runtime_g1;

DO $$
BEGIN
    IF control_plane.session_workspace_snapshot_failed(gen_random_uuid(), NULL, gen_random_uuid()) IS DISTINCT FROM false
       OR control_plane.session_workspace_snapshot_failed(gen_random_uuid(), gen_random_uuid(), gen_random_uuid()) IS DISTINCT FROM false
    THEN
        RAISE EXCEPTION 'Workspace snapshot failure admitted an absent scope';
    END IF;
END $$;

ROLLBACK;
