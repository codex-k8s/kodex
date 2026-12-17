DO $$
DECLARE
    folder oid := 'control_plane.vfs_result_files'::regclass;
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint WHERE conrelid=folder AND contype='f'
        AND confrelid='control_plane.artifact_heads'::regclass AND confdeltype='c' AND convalidated
    ) OR has_table_privilege('control_plane_runtime',folder,'UPDATE,DELETE,TRUNCATE')
       OR NOT has_table_privilege('control_plane_runtime',folder,'SELECT')
       OR NOT has_table_privilege('control_plane_runtime',folder,'INSERT')
    THEN
        RAISE EXCEPTION 'Invalid result folder parent or privileges';
    END IF;
END $$;
