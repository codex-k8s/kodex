DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_proc p
        WHERE p.oid = 'control_plane.purge_project_database(uuid,uuid,text)'::regprocedure
          AND p.proowner = 'control_plane_owner'::regrole AND p.prosecdef
          AND p.proconfig = ARRAY['search_path=pg_catalog'] AND p.provolatile = 'v'
          AND cardinality(p.proacl) = 2 AND p.proacl @> ARRAY[
              'control_plane_owner=X/control_plane_owner'::aclitem,
              'control_plane_runtime=X/control_plane_owner'::aclitem
          ]
          AND md5(p.prosrc) = 'dabcb63eb646e98eb28e04af39d8ede3'
    ) THEN
        RAISE EXCEPTION 'Invalid result folder purge body or authority';
    END IF;
END $$;
