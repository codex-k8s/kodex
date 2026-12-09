BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;
SET LOCAL statement_timeout = '15s';
SET LOCAL lock_timeout = '500ms';
SET LOCAL search_path = pg_catalog;

SELECT jsonb_build_object(
    'database', current_database(),
    'readOnly', current_setting('transaction_read_only'),
    'gooseVersion', (SELECT max(version_id) FILTER (WHERE is_applied) FROM public.goose_db_version),
    'serverVersionNum', current_setting('server_version_num')::integer,
    'owner', (SELECT pg_get_userbyid(relowner) FROM pg_class WHERE oid = 'control_plane.chat_pins'::regclass),
    'primaryKey', (SELECT pg_get_constraintdef(oid) FROM pg_constraint
        WHERE conrelid = 'control_plane.chat_pins'::regclass AND contype = 'p'),
    'actorForeignKeys', (SELECT count(*) FROM pg_constraint
        WHERE conrelid = 'control_plane.chat_pins'::regclass AND contype = 'f' AND convalidated
          AND confrelid IN ('control_plane.organizations'::regclass, 'control_plane.subjects'::regclass)),
    'runtimeRead', has_table_privilege('control_plane_runtime', 'control_plane.chat_pins', 'SELECT'),
    'runtimeInsert', has_table_privilege('control_plane_runtime', 'control_plane.chat_pins', 'INSERT'),
    'runtimeUpdateAll', has_table_privilege('control_plane_runtime', 'control_plane.chat_pins', 'UPDATE'),
    'runtimeDelete', has_table_privilege('control_plane_runtime', 'control_plane.chat_pins', 'DELETE'),
    'runtimeRewriteSubject', has_column_privilege('control_plane_runtime', 'control_plane.chat_pins', 'subject_id', 'UPDATE'),
    'runtimeRewriteOrganization', has_column_privilege('control_plane_runtime', 'control_plane.chat_pins', 'organization_id', 'UPDATE'),
    'runtimeUpdateList', has_column_privilege('control_plane_runtime', 'control_plane.chat_pins', 'items', 'UPDATE')
);

COMMIT;
