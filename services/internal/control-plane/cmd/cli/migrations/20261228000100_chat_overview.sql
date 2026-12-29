-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout = '8s';
SET LOCAL statement_timeout = '30s';

INSERT INTO control_plane.permission_registry
    (permission_key, name_key, description_key, risk, allowed_scopes, resource_kinds, owner_condition_supported)
VALUES ('chat.overview', 'i18n:PERMISSION_CHAT_OVERVIEW_NAME', 'i18n:PERMISSION_CHAT_OVERVIEW_DESCRIPTION',
        'ADMIN', ARRAY['ORGANIZATION'], ARRAY['ORGANIZATION'], false);
RESET ROLE;

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
    RAISE EXCEPTION 'Chat overview migration is forward-only';
END $$;
-- +goose StatementEnd
