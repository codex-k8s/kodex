-- Read-only owner drain после полного postcondition целевой схемы.
-- Никаких business payload, credentials либо изменения leases.
BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;
SET LOCAL statement_timeout='15s'; SET LOCAL lock_timeout='500ms'; SET LOCAL search_path=pg_catalog;
-- До внедрения вебхуков таблицы ещё нет. После перехода отсутствие
-- таблицы или попытка отправки без подтверждения блокирует смену исполнителя.
-- Запланированная очередь остаётся в БД, пока обработчики остановлены.
DO $delivery$
BEGIN
 IF (SELECT max(version_id) FROM public.goose_db_version WHERE is_applied)>=20261230001000
    OR to_regclass('control_plane.automation_actions') IS NOT NULL THEN
   IF EXISTS (SELECT 1 FROM control_plane.automation_actions WHERE state IN ('CLAIMED','SENDING')) THEN
     RAISE EXCEPTION 'Automation delivery in progress';
   END IF;
 END IF;
END
$delivery$;
SELECT jsonb_build_object('profile','PORTABLE_COMPONENT_DRAIN_V1','database',current_database(),
 'readOnly',current_setting('transaction_read_only'),
 'gooseVersion',(SELECT max(version_id) FROM public.goose_db_version WHERE is_applied),
 'activeRuntimeLeases',(SELECT count(*) FROM control_plane.runtime_leases WHERE state='CLAIMED'),
 'activeArchiveTasks',(SELECT count(*) FROM control_plane.session_archive_tasks WHERE state IN ('READY','CLAIMED')),
 'activeRuntimeRuns',(SELECT count(*) FROM control_plane.runs WHERE state NOT IN ('SUCCEEDED','FAILED','CANCELLED')),
 'activeRunNodes',(SELECT count(*) FROM control_plane.run_nodes WHERE state IN ('QUEUED','RUNNING','WAITING')),
 'activeSessionTurns',(SELECT count(*) FROM control_plane.session_turns WHERE state IN ('QUEUED','RUNNING')),
 'claimedRuntimeLeases',(SELECT count(*) FROM control_plane.runtime_leases WHERE state='CLAIMED'),
 'openBuilds',(SELECT count(*) FROM control_plane.image_builds WHERE stage NOT IN ('COMPLETED','FAILED','CANCELLED','EXPIRED','DEAD_LETTER')),
 'pendingAdmissions',(SELECT count(*) FROM control_plane.image_artifacts WHERE admission_state IN ('PENDING','CLAIMED')),
 'pendingPromotions',(SELECT count(*) FROM control_plane.role_image_promotion_requests WHERE state IN ('QUEUED','PROMOTING'))+
  (SELECT count(*) FROM control_plane.image_artifacts a WHERE a.promotion_state IN ('CLAIMED','AUTHORIZED')
   AND NOT EXISTS(SELECT 1 FROM control_plane.role_image_promotion_requests r WHERE r.id=a.promotion_request_id
    AND r.image_artifact_id=a.id AND r.organization_id=a.organization_id AND r.project_id IS NOT DISTINCT FROM a.project_id
    AND r.state IN ('QUEUED','PROMOTING'))),
 'activeModelCatalogTasks',(SELECT count(*) FROM control_plane.provider_model_catalog_tasks WHERE state IN ('PENDING','CLAIMED')),
 'activeRenewalTasks',(SELECT count(*) FROM control_plane.provider_credential_renewal_tasks WHERE state IN ('CLAIMED','AUTHORIZED','UNKNOWN_OUTCOME')),
 'oldClaimSessions',(SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND pid<>pg_backend_pid()
  AND query LIKE '%WITH candidates AS%' AND query LIKE '%UPDATE control_plane.outbox_events e SET state=%')
,
 'activeIntegrationInvocations',(
    SELECT count(*) FROM control_plane.integration_invocations i
    WHERE (i.state NOT IN ('SUCCEEDED','FAILED','CANCELLED','REJECTED','EXPIRED')
      -- История неопределённого эффекта сохраняется. Повторный опрос по этим
      -- операциям закрывается при четвёртом поколении выдачи. Активный корень,
      -- узел или неполный отзыв аренды по-прежнему блокируют переход.
      AND NOT EXISTS (
        SELECT 1 FROM control_plane.runs r
        JOIN control_plane.run_nodes n ON n.run_id=r.id AND n.organization_id=r.organization_id
        WHERE r.id=i.run_id AND n.id=i.node_id AND i.organization_id=r.organization_id
          AND r.parent_run_id IS NULL AND r.state IN ('SUCCEEDED','CANCELLED','FAILED')
          AND n.state IN ('SUCCEEDED','CANCELLED','FAILED')
          AND i.state='UNKNOWN_OUTCOME' AND i.operation=i.capability_key
          AND (
            (i.generation=4 AND i.claimed_recovery_read_only
             AND i.operation IN ('jira.issue.create','jira.issue.comment.write','jira.issue.description.update',
               'confluence.page.create','confluence.page.update','gitlab.issue.create','gitlab.merge_request.create',
               'github.git.push','github.git.propose','gitlab.git.push','gitlab.git.propose'))
            -- Потерянное чтение ssh-managed не выдаётся повторно. После снятия
            -- аренды выжидаем ещё максимальный срок намерения (30 секунд).
            -- Команды записи и произвольное исполнение сюда не входят.
            OR (i.generation=1 AND i.claimed_recovery_read_only IS FALSE
             AND r.root_run_id=r.id AND n.root_run_id=r.id
             AND i.risk='READ' AND i.approval_policy='NONE' AND i.resource_kind='SSH_TARGET'
             AND i.safe_error_code='INTEGRATION_OUTCOME_UNKNOWN'
             AND i.updated_at < now()-interval '30 seconds'
             AND i.claimed_lease_ref<>'' AND i.claimed_fence_digest~'^[0-9a-f]{64}$'
             AND i.operation IN ('ssh.target.inspect','ssh.system.read','ssh.process.list',
               'ssh.file.list','ssh.file.stat','ssh.file.read','ssh.service.read','ssh.receipt.read','ssh.journal.read')
             AND EXISTS (SELECT 1 FROM control_plane.integration_connections c
               WHERE c.id=i.connection_id AND c.organization_id=i.organization_id AND c.definition_key='ssh-managed'))
          )
          AND i.claimed_workload='integration-gateway' AND i.effect_receipt_id IS NULL
          AND i.lease_ref IS NULL AND i.effect_fence_digest IS NULL
          AND i.lease_expires_at IS NULL AND i.workload_instance IS NULL))
      -- До появления колонки резервное значение берётся из внешнего запроса.
      -- Не преобразуем строку с двоичным архивом исходников целиком в JSON.
      OR EXISTS (SELECT 1 FROM (VALUES (NULL::text)) prior(application_state)
                 WHERE i.operation='application.build' AND
                 (SELECT application_state FROM (SELECT i.*) current_row)
                 IN ('BUILD_PENDING','BUILDING','ADMISSION_PENDING','ADMITTING',
                     'PROMOTION_PENDING','PROMOTING','AUTHORIZED'))),
 'activeIntegrationConnectionTests',(SELECT count(*) FROM control_plane.integration_connection_tests WHERE state IN ('DUE','CLAIMED')),
 'activePersonalCredentialTests',(SELECT count(*) FROM control_plane.integration_personal_credential_tests WHERE state IN ('DUE','CLAIMED','PROBING')),
 'activeRepositoryBundles',(SELECT count(*) FROM control_plane.repository_bundle_publications WHERE state IN ('WAITING_APPROVAL','QUEUED','CLAIMED','EFFECT_STARTED','UNKNOWN_OUTCOME')),
 'activeConfigurationSources',(SELECT count(*) FROM control_plane.managed_configuration_source_work WHERE state IN ('QUEUED','CLAIMED')),
 'activeConfigurationWritebacks',(SELECT count(*) FROM control_plane.managed_configuration_writebacks WHERE state IN ('WAITING_APPROVAL','QUEUED','CLAIMED','EFFECT_STARTED','UNKNOWN_OUTCOME')),
 'activeInteractionDeliveries',(SELECT count(*) FROM control_plane.interaction_deliveries WHERE state IN ('WAITING_APPROVAL','DUE','CLAIMED') OR (state='FAILED' AND completed_at IS NULL)))::text;
ROLLBACK;
