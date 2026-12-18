-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout = '8s';
SET LOCAL statement_timeout = '30s';

-- Один предел на файл применяется и при запуске, и при досылке. Действующие
-- настройки размера файла, версии и наследование сотрудниками сохраняются.
ALTER TABLE control_plane.installation_file_limits DROP COLUMN delivery_size_limit_mib;
ALTER TABLE control_plane.agents DROP COLUMN delivery_size_limit_mib;

RESET ROLE;

-- +goose Down
-- +goose StatementBegin
DO $$ BEGIN
    RAISE EXCEPTION 'Session delivery limits migration is forward-only';
END $$;
-- +goose StatementEnd
