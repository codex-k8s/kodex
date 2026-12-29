"""Одна подтверждённая операция копирования в организации установки. Без универсальной очереди команд."""

from dataclasses import dataclass
from pathlib import Path
import subprocess

import maintenance_backup as worker
import portable_rehearsal as rehearsal
import portable_wizard as wizard
import provider_catalog_request as database


# Старый выпуск не продлевает предложение пробы для ещё неизвестной ему схемы.
# Точный каталог и история восстановленной копии по-прежнему проверяются в trial.
SUPPORTED = tuple(sorted(rehearsal.RESTORED))
SCHEMA_GUARD = (
    '(SELECT max(version_id) FROM public.goose_db_version WHERE is_applied) IN ('
    + ','.join(map(str, SUPPORTED)) + ')'
)

# Источник определён установленным исполнителем. Подмена каталога не переносит на него старую заявку.
OFFER = """
WITH offered AS (
 INSERT INTO control_plane.installation_backup AS b (organization_id,target_sha256,offered_until,rehearsal_until)
 SELECT organization_id,{target},clock_timestamp()+interval '2 minutes',clock_timestamp()+interval '2 minutes'
 FROM control_plane.owner_claim_contracts
 WHERE stable_key='installation-owner' AND state='CLAIMED' AND {guard}
 ON CONFLICT (organization_id) DO UPDATE SET
   offered_until=excluded.offered_until, rehearsal_until=excluded.rehearsal_until
 WHERE b.target_sha256=excluded.target_sha256
 RETURNING *
)
SELECT coalesce((SELECT json_build_object('step',step,'operation',operation_id,'version',version,
 'action',operation_kind,'source',CASE WHEN operation_kind='TEST_LATEST' THEN
   json_build_object('operation',source_operation_id,'digest',archive_sha256,'size',archive_bytes) END,
 'expired',expires_at<=clock_timestamp()) FROM offered),'{{}}'::json);
"""

# Повторное чтение блокирует и сверяет именно то назначение, которое действовало при подтверждении.
LOCKED = """
WITH original AS MATERIALIZED (
 SELECT b.* FROM control_plane.installation_backup b
 WHERE b.target_sha256={target} AND b.operation_id={operation} AND b.version={version}
 AND b.step={before} AND b.operation_kind={action} AND {guard} FOR UPDATE
), eligible AS MATERIALIZED (
 SELECT 1 FROM control_plane.installation_backup_owners o JOIN original b USING(organization_id)
 WHERE o.actor_id=b.requested_by AND o.binding_id=b.binding_id AND o.binding_version=b.binding_version
 AND o.claim_version=b.claim_version AND b.expires_at>clock_timestamp() FOR SHARE OF o
)
"""
CHECK = LOCKED + "SELECT json_build_object('changed',EXISTS(SELECT FROM eligible));"
TRANSITION = LOCKED + """
, changed AS (
 UPDATE control_plane.installation_backup b SET
   version=b.version+1, updated_at=clock_timestamp(), step={after},
   offered_until=CASE WHEN {after}='SUCCEEDED' THEN clock_timestamp()+interval '2 minutes' ELSE b.offered_until END,
   rehearsal_until=CASE WHEN {after}='SUCCEEDED' THEN clock_timestamp()+interval '2 minutes' ELSE b.rehearsal_until END,
   expires_at=CASE WHEN b.step='REQUESTED' AND {after} IN ('CREATING','VERIFYING')
                   THEN clock_timestamp()+interval '40 minutes' ELSE b.expires_at END,
   problem={problem}, archive_sha256=CASE WHEN b.operation_kind='TEST_LATEST' THEN b.archive_sha256 ELSE {digest} END,
   archive_bytes=CASE WHEN b.operation_kind='TEST_LATEST' THEN b.archive_bytes ELSE {size} END
 FROM original a WHERE b.organization_id=a.organization_id AND b.version=a.version
 AND ({after} IN ('UNCONFIRMED','FAILED') OR EXISTS (SELECT FROM eligible))
 AND (a.step<>'UNCONFIRMED' OR {after}<>'FAILED'
      OR (a.expires_at<=clock_timestamp() AND {problem}='RECEIPT_REQUIRED'))
 RETURNING b.*
), logged AS (
 INSERT INTO control_plane.audit_events (
    ref, organization_id, actor_id, action, resource_kind, resource_ref, outcome, safe_summary, correlation_ref
 )
 SELECT 'aud_'||encode(public.gen_random_bytes(18),'hex'),b.organization_id,b.requested_by,
 'controlplane.installation.backup.'||lower(b.step),'ORGANIZATION',org.ref,
 CASE WHEN b.step IN ('UNCONFIRMED','FAILED') THEN 'FAILED' ELSE 'SUCCEEDED' END,
 'i18n:INSTALLATION_BACKUP_'||b.step,b.operation_id
 FROM changed b JOIN control_plane.organizations org ON org.id=b.organization_id
 RETURNING 1
)
SELECT json_build_object('changed',EXISTS(SELECT FROM logged));
"""

NEXT = {
    'REQUESTED': ('CREATING', 'VERIFYING', 'FAILED'),
    'CREATING': ('CREATING', 'VERIFYING', 'UNCONFIRMED', 'FAILED'),
    'VERIFYING': ('VERIFYING', 'TESTING', 'SUCCEEDED', 'UNCONFIRMED', 'FAILED'),
    'TESTING': ('TESTING', 'SUCCEEDED', 'UNCONFIRMED', 'FAILED'),
    'UNCONFIRMED': ('UNCONFIRMED', 'SUCCEEDED', 'FAILED'),
}


@dataclass
class Request:
    run_sql: object
    target: str
    operation: str
    version: int
    step: str
    action: str
    expired: bool
    source: dict | None = None

    def change(self, after, *, evidence=None, problem=''):
        wizard.require(
            after in NEXT[self.step]
            and wizard.HEX.fullmatch(self.operation)
            and self.action in worker.ACTIONS
            and type(self.version) is int
            and self.version > 0
            and (after == 'SUCCEEDED') == (evidence is not None),
            worker.INVALID,
        )
        text = database.sql_text
        if evidence:
            wizard.require(
                evidence.restored == (self.action != 'CREATE')
                and (self.action != 'TEST_LATEST' or (self.source and self.source['digest'] == evidence.digest
                     and self.source['size'] == evidence.size))
                and wizard.HEX.fullmatch(evidence.digest)
                and type(evidence.size) is int
                and 5 < evidence.size <= 2**31,
                worker.INVALID,
            )
        result = self.run_sql(
            CHECK if after == self.step else TRANSITION,
            operation=text(self.operation),
            version=self.version,
            before=text(self.step),
            action=text(self.action),
            after=text(after),
            problem=text(problem),
            digest=text(evidence.digest) if evidence else 'NULL',
            size=evidence.size if evidence else 'NULL',
        )
        if result.get('changed') is not True:
            return False
        if self.step == after:
            return True
        self.step = after
        self.version += 1
        return True

    def expire_unconfirmed(self, fields):
        # Завершаем только ожидание подтверждения. Содержимое копии не трогаем.
        wizard.require(self.expired and self.step == 'UNCONFIRMED', worker.INVALID)
        directory = worker.output(fields, self.operation)
        with worker.worker_guard(directory):
            wizard.require(worker.offer(fields) == self.target, worker.INVALID)
            try:
                wizard.private_directory(directory)
            except FileNotFoundError:
                self.change('FAILED', problem='RECEIPT_REQUIRED')
                return
            with wizard.lock_directory(directory):
                self.change('FAILED', problem='RECEIPT_REQUIRED')

    def process(self, fields):
        # Только переход из REQUESTED разрешает внешнее действие. После перезапуска только сверка.
        observe = self.step != 'REQUESTED'
        if self.expired:
            if not observe:
                self.change('FAILED', problem='AUTHORITY_EXPIRED')
            elif self.step == 'UNCONFIRMED':
                self.expire_unconfirmed(fields)
            else:
                self.change('UNCONFIRMED', problem='RECEIPT_REQUIRED')
            return
        if not observe and not self.change('VERIFYING' if self.action == 'TEST_LATEST' else 'CREATING'):
            self.change('FAILED', problem='AUTHORITY_EXPIRED')
            return
        try:

            def authorize(step):
                return self.change(self.step if observe else step)

            result = worker.execute(fields, self.operation, self.target, self.action, authorize, observe=observe, source=self.source)
            if not self.change('SUCCEEDED', evidence=result) and self.step != 'UNCONFIRMED':
                self.change('UNCONFIRMED', problem='AUTHORITY_EXPIRED')
        except (wizard.Rejected, OSError, ValueError, KeyError, subprocess.SubprocessError) as error:
            if self.step == 'UNCONFIRMED':
                return
            reason = str(error)
            if reason == 'BACKUP_SOURCE_CHANGED' and self.step == 'VERIFYING' and not observe:
                self.change('FAILED', problem='TARGET_CHANGED')
            elif reason == 'BACKUP_NODE_REQUIRED' and self.step == 'CREATING' and not observe:
                self.change('FAILED', problem='SERVICE_UNAVAILABLE')
            elif reason == 'BACKUP_STORAGE_LOW' and not observe:
                self.change('FAILED', problem='STORAGE_LOW')
            elif (
                self.step == 'TESTING'
                and reason in ('REHEARSAL_FAILED', 'REHEARSAL_CATALOG_INVALID')
                and not observe
            ):
                self.change('FAILED', problem='TRIAL_FAILED')
            else:
                self.change('UNCONFIRMED', problem='RECEIPT_REQUIRED')


def cycle(state, fields, target, binding):
    wizard.require(wizard.HEX.fullmatch(target) and worker.offer(fields) == target, worker.INVALID)

    def run_sql(template, **arguments):
        statement = template.format(
            guard=database.postgres_guard(binding) + ' AND ' + SCHEMA_GUARD, target=database.sql_text(target), **arguments
        )
        return database.execute(state, binding, statement)

    item = run_sql(OFFER)
    wizard.require(item.get('step') in (*NEXT, 'READY', 'FAILED', 'SUCCEEDED'), worker.INVALID)
    if item['step'] in NEXT:
        wizard.require(wizard.HEX.fullmatch(item['operation']), worker.INVALID)
        request = Request(run_sql, target, **item)
        # Не перезаписываем недостоверный результат, пока нет локальной квитанции.
        if (
            request.step == 'UNCONFIRMED'
            and not request.expired
            and not (Path(fields['state']) / ('backup-' + request.operation) / 'intent.json').exists()
        ):
            return request.step
        request.process(fields)
        return request.step
    return item['step']
