-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout='8s';
SET LOCAL statement_timeout='45s';

-- Расширяем только проверку новой квитанции контроллера, сохраняя прежнюю проверку BIND.
-- Хранимые квитанции и поколения не переписываются.
-- +goose StatementBegin
DO $pre_main$
DECLARE
    validator oid := 'control_plane.guard_session_workspace_storage()'::regprocedure;
    definition text;
    before_guard constant text := $before$
        IF v_ack IS NULL OR jsonb_typeof(v_join)<>'object' OR (SELECT count(*) FROM jsonb_object_keys(v_join))<>6 OR
            NOT (v_join ?& ARRAY['schema','scope','workspace_ref','generation','writer','joined']) OR
            v_join->>'schema' IS DISTINCT FROM 'kodex.runtime-workspace-quiescence.v1' OR v_join->'joined' IS DISTINCT FROM 'true'::jsonb OR
            (v_join-'schema'-'joined') IS DISTINCT FROM (v_ack-'schema') THEN
$before$;
    after_guard constant text := $after$
        IF v_ack IS NULL OR jsonb_typeof(v_join)<>'object' OR
            (v_join ? 'stopped_before_main' AND v_join->'stopped_before_main' IS DISTINCT FROM 'true'::jsonb) OR
            (SELECT count(*) FROM jsonb_object_keys(v_join-'stopped_before_main'))<>6 OR
            NOT (v_join ?& ARRAY['schema','scope','workspace_ref','generation','writer','joined']) OR
            v_join->>'schema' IS DISTINCT FROM 'kodex.runtime-workspace-quiescence.v1' OR v_join->'joined' IS DISTINCT FROM 'true'::jsonb OR
            (v_join-'schema'-'joined'-'stopped_before_main') IS DISTINCT FROM (v_ack-'schema') THEN
$after$;
BEGIN
    SELECT pg_catalog.pg_get_functiondef(p.oid) INTO STRICT definition
    FROM pg_catalog.pg_proc p
    WHERE p.oid=validator AND p.proowner='control_plane_owner'::regrole AND NOT p.prosecdef
      AND p.proconfig=ARRAY['search_path=pg_catalog'] AND p.prorettype='trigger'::regtype;
    IF (length(definition)-length(replace(definition,before_guard,'')))/length(before_guard)<>1 THEN
        RAISE EXCEPTION 'session workspace quiescence validator predecessor changed';
    END IF;
    EXECUTE replace(definition,before_guard,after_guard);
END
$pre_main$;
-- +goose StatementEnd

RESET ROLE;

-- +goose Down
-- +goose StatementBegin
DO $pre_main$
BEGIN
    RAISE EXCEPTION 'workspace pre-main observations require a forward-only migration';
END
$pre_main$;
-- +goose StatementEnd
