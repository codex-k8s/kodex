-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout='8s';
SET LOCAL statement_timeout='45s';

-- Первая привязка остаётся неизменной. Новая строка действует с номера
-- принятого хода и не меняет ни историю ревизий, ни владельца хранилища.
ALTER TABLE control_plane.session_model_catalog_bindings
    DROP CONSTRAINT session_model_catalog_bindings_pkey,
    ADD COLUMN first_turn bigint NOT NULL DEFAULT 1 CHECK (first_turn > 0),
    ADD COLUMN fixed_profile text,
    ADD COLUMN fixed_model text,
    ADD COLUMN user_selected boolean NOT NULL DEFAULT false,
    ADD PRIMARY KEY (session_id, first_turn),
    ADD CONSTRAINT session_model_choice_shape CHECK (
        (fixed_profile IS NULL AND fixed_model IS NULL AND NOT user_selected AND first_turn = 1)
        OR (fixed_profile IS NOT NULL AND fixed_profile <> '' AND fixed_model IS NOT NULL
            AND octet_length(fixed_model) BETWEEN 1 AND 128 AND (first_turn = 1 OR user_selected))
    );

-- +goose StatementBegin
CREATE FUNCTION control_plane.session_model_binding(p_org uuid, p_session uuid, p_turn bigint DEFAULT NULL)
RETURNS SETOF control_plane.session_model_catalog_bindings
LANGUAGE sql STABLE ROWS 1
SET search_path = pg_catalog, control_plane
AS $$
 SELECT binding.* FROM control_plane.session_model_catalog_bindings binding
 WHERE binding.organization_id=p_org AND binding.session_id=p_session
   AND (p_turn IS NULL OR binding.first_turn<=p_turn)
 ORDER BY binding.first_turn DESC LIMIT 1
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION control_plane.session_model_binding(uuid,uuid,bigint) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION control_plane.session_model_binding(uuid,uuid,bigint) TO control_plane_runtime;
RESET ROLE;

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN RAISE EXCEPTION 'Session model selection history is forward-only'; END $$;
-- +goose StatementEnd
