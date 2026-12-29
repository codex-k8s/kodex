-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout='8s';
SET LOCAL statement_timeout='45s';

-- После вытеснения исполнителя одна попытка может получить новую ревизию.
-- Сохраняем неизменяемую историю и уникальность по current_runtime_revision_id.
ALTER TABLE control_plane.session_continuation_notices
    DROP CONSTRAINT session_continuation_notices_session_id_turn_id_node_id_att_key;
RESET ROLE;

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN RAISE EXCEPTION 'Continuation revision migration is forward-only'; END $$;
-- +goose StatementEnd
