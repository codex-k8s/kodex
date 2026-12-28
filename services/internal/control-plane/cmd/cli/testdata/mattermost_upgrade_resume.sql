-- Снимаем ограничение только на одноразовой базе, созданной для этого сценария.
ALTER TABLE public.goose_db_version DROP CONSTRAINT mattermost_upgrade_interruption;
