DO $$
DECLARE
    preparation oid := 'control_plane.runtime_image_preparations'::regclass;
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint WHERE conrelid = preparation AND convalidated
        AND conname = 'runtime_image_preparations_paused_check'
        AND pg_get_constraintdef(oid) LIKE '%SUSPENDED%fence_sha256%claim_expires_at IS NULL%observed IS NULL%updated_at < deadline_at%'
    ) OR NOT EXISTS (
        SELECT 1 FROM pg_index WHERE indrelid = preparation AND indisvalid AND indisunique
        AND indexrelid = 'control_plane.runtime_image_preparations_active_attempt'::regclass
        AND pg_get_indexdef(indexrelid) LIKE '%(organization_id, node_id, execution_generation, attempt)%state <> %SUSPENDED%'
    ) OR NOT EXISTS (
        SELECT 1 FROM pg_index WHERE indrelid = preparation AND indisvalid AND indisunique
        AND indexrelid = 'control_plane.runtime_image_preparations_open'::regclass
    ) OR has_column_privilege('control_plane_runtime', preparation, 'deadline_at', 'UPDATE')
       OR has_column_privilege('control_plane_runtime', preparation, 'work', 'UPDATE')
       OR has_table_privilege('control_plane_runtime', preparation, 'DELETE')
       OR NOT has_column_privilege('control_plane_runtime', preparation, 'state', 'UPDATE')
    THEN
        RAISE EXCEPTION 'Invalid capacity pause constraints or privileges';
    END IF;
END $$;
