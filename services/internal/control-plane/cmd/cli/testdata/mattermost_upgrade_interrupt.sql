-- Временный отказ в записи номера версии завершает транзакцию после применения DDL.
ALTER TABLE public.goose_db_version ADD CONSTRAINT mattermost_upgrade_interruption
    CHECK (version_id <> 20261228000400);
