SELECT (to_jsonb(fn)-'prosrc')::text, md5(fn.prosrc), to_jsonb(guard)::text
FROM pg_proc fn JOIN pg_trigger guard ON guard.tgfoid=fn.oid
WHERE fn.oid='control_plane.guard_workflow_rework_node()'::regprocedure
  AND guard.tgrelid='control_plane.run_nodes'::regclass
  AND guard.tgname='workflow_rework_node_guard';
