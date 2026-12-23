"""Приём только подтверждённых планов готовности через штатного исполнителя установки."""

import json
import subprocess

import portable_availability as readiness
import portable_wizard as wizard
import provider_catalog_request as database
import provider_catalog_rollout as rollout

INVALID = 'AVAILABILITY_TARGET_CHANGED'
UNKNOWN = 'AVAILABILITY_UNCONFIRMED'

# Прочитать принятую попытку нужно и после отзыва назначения, чтобы закрыть её
# с ошибкой. Право на изменение служб проверяется отдельно в TRANSITION.
READ = """
SELECT coalesce((SELECT json_build_object(
 'step',b.step,'operation',b.operation_id,'version',b.version,'plan',b.plan_sha256,
 'expired',b.expires_at<=clock_timestamp(),'intervals',b.intervals,
 'verified',b.verified,'checking',b.checking)
 FROM control_plane.installation_availability b
 WHERE b.target_sha256={target} AND {guard}),'{{}}'::json);
"""

# Продление того же предложения не меняет версию. Новое предложение не может
# подменить принятое решение, в том числе при потере ответа после записи.
OFFER = """
WITH offered AS (
 INSERT INTO control_plane.installation_availability AS b
 (organization_id,target_sha256,plan_sha256,intervals,offered_until)
 SELECT organization_id,{target},{plan},{intervals},clock_timestamp()+interval '2 minutes'
 FROM control_plane.owner_claim_contracts
 WHERE stable_key='installation-owner' AND state='CLAIMED' AND {guard}
 ON CONFLICT (organization_id) DO UPDATE SET
   offered_until=excluded.offered_until, plan_sha256=excluded.plan_sha256,
   intervals=excluded.intervals, version=b.version+(b.step<>'READY' OR b.plan_sha256<>excluded.plan_sha256)::int,
   updated_at=CASE WHEN b.step='READY' AND b.plan_sha256=excluded.plan_sha256 THEN b.updated_at ELSE clock_timestamp() END,
   step='READY', operation_id=NULL,requested_by=NULL,binding_id=NULL,binding_version=NULL,
   claim_version=NULL,expires_at=NULL,verified=0,checking=false,problem=''
 WHERE b.target_sha256=excluded.target_sha256 AND
  (b.step='READY' OR ((b.step='FAILED' OR (b.step='SUCCEEDED' AND b.plan_sha256<>excluded.plan_sha256))
    AND b.updated_at<clock_timestamp()-interval '2 minutes'))
 RETURNING 1
)
SELECT json_build_object('offered',EXISTS(SELECT FROM offered));
"""

TRANSITION = """
WITH original AS MATERIALIZED (
 SELECT b.* FROM control_plane.installation_availability b
 WHERE b.target_sha256={target} AND b.operation_id={operation} AND b.version={version}
 AND b.plan_sha256={plan} AND b.step={before} AND {guard} FOR UPDATE
), eligible AS MATERIALIZED (
 SELECT 1 FROM control_plane.installation_backup_owners o JOIN original b USING(organization_id)
 WHERE o.actor_id=b.requested_by AND o.binding_id=b.binding_id AND o.binding_version=b.binding_version
 AND o.claim_version=b.claim_version AND b.expires_at>clock_timestamp() FOR SHARE OF o
), changed AS (
 UPDATE control_plane.installation_availability b SET
   version=b.version+1,updated_at=clock_timestamp(),step={after},verified={verified},checking={checking},
   expires_at=CASE WHEN b.step='REQUESTED' AND {after}='APPLYING'
     THEN clock_timestamp()+interval '10 minutes' ELSE b.expires_at END,
   problem={problem},offered_until=CASE WHEN {after}='FAILED' THEN clock_timestamp() ELSE b.offered_until END
 FROM original a WHERE b.organization_id=a.organization_id AND b.version=a.version
 AND ({after}='FAILED' OR EXISTS(SELECT FROM eligible))
 RETURNING b.*
), logged AS (
 INSERT INTO control_plane.audit_events (
    ref, organization_id, actor_id, action, resource_kind, resource_ref, outcome, safe_summary, correlation_ref
 )
 SELECT 'aud_'||encode(public.gen_random_bytes(18),'hex'),b.organization_id,b.requested_by,
 'controlplane.installation.availability.'||lower(b.step),'ORGANIZATION',org.ref,
 CASE WHEN b.step='FAILED' THEN 'FAILED' ELSE 'SUCCEEDED' END,
 'i18n:INSTALLATION_AVAILABILITY_'||b.step,b.operation_id
 FROM changed b JOIN control_plane.organizations org ON org.id=b.organization_id
 RETURNING 1
)
SELECT json_build_object('changed',EXISTS(SELECT FROM logged));
"""

def target(state, connection, folder, binding):
    return identity(readiness.snapshot(state, connection), binding, folder)


def identity(plan, binding, folder):
    """Фиксирует установку и базу. При смене состава служб требуется отдельный новый план."""
    pins = {k: plan[k] for k in ('context', 'connection', 'target', 'installation')}
    pins.update(directory=str(folder), backend=binding['backend'], statefulSetUID=binding['statefulSetUID'])
    return wizard.checksum(json.dumps(pins, sort_keys=True).encode())


def intervals(plan):
    services = plan['services']
    wizard.require(tuple(s['name'] for s in services) == readiness.COMPONENTS, INVALID)
    result = [s['before'] for s in services]
    wizard.require(all(type(i) is int and 0 <= i < 2**31 for i in result), INVALID)
    return result


def transition(run, item, step, *, problem='', checked=False, checking=False):
    """Один CAS на каждый переход. Повтор после потерянной квитанции начинает только чтение."""
    text = database.sql_text
    wizard.require(
        item['step'] in ('REQUESTED', 'APPLYING')
        and wizard.HEX.fullmatch(item['operation']) and wizard.HEX.fullmatch(item['plan'])
        and type(item['version']) is int and item['version'] > 0
        and type(item['verified']) is int and 0 <= item['verified'] <= 5
        and type(item['checking']) is bool,
        INVALID,
    )
    verified = item['verified'] + int(checked)
    if step == 'FAILED':
        checking = item['checking']
    result = run(TRANSITION, before=text(item['step']), after=text(step),
                 version=item['version'], operation=text(item['operation']), plan=text(item['plan']),
                 problem=text(problem), verified=verified, checking='true' if checking else 'false')
    wizard.require(result.get('changed') is True, 'AUTHORITY_EXPIRED')
    item.update(step=step, verified=verified, checking=checking, version=item['version'] + 1)


def process(state, connection, folder, run, item):
    """Право на запись выдаёт только свежий переход REQUESTED → APPLYING."""
    path = folder / ('plan-' + item['operation'] + '.json')
    try:
        if item['expired']:
            transition(run, item, 'FAILED', problem='AUTHORITY_EXPIRED')
            return
        if item['step'] == 'REQUESTED':
            plan = readiness.snapshot(state, connection)
            review = readiness.preview(plan)
            wizard.require(review.changes and review.digest == item['plan'] and
                           intervals(plan) == item['intervals'], INVALID)
            wizard.write_json(path, plan, replace=True)
            transition(run, item, 'APPLYING')
            pending = [s['name'] for s in plan['services'] if s['before'] < s['after']]

            def progress(name, observed):
                wizard.require(item['verified'] < len(pending) and pending[item['verified']] == name
                               and item['checking'] == observed, INVALID)
                if not observed:
                    # Все предыдущие изменения должны быть подтверждены. Остальные службы
                    # должны соответствовать исходному снимку вплоть до новой записи.
                    current = readiness.snapshot(state, connection)
                    remaining = set(pending[item['verified']:])
                    expected = plan | {'services': [
                        s | {'expected': s['original'], 'after': s['before']} if s['name'] in remaining else s
                        for s in plan['services']
                    ]}
                    wizard.require(readiness.verified(expected, current), INVALID)
                transition(run, item, 'APPLYING', checked=observed, checking=not observed)

            readiness.apply(state, plan, folder, review, progress=progress)
        else:
            # При потере подтверждения патча можно доказать только окончательный результат.
            plan = wizard.read_json(path)
            wizard.require(readiness.preview(plan).digest == item['plan'] and
                           intervals(plan) == item['intervals'], UNKNOWN)
        actual = readiness.snapshot(state, connection)
        wizard.require(readiness.verified(plan, actual), UNKNOWN)
        count = sum(s['before'] != s['after'] for s in plan['services'])
        wizard.require(item['verified'] + int(item['checking']) == count, UNKNOWN)
        transition(run, item, 'SUCCEEDED', checked=item['checking'])
    except (OSError, ValueError, KeyError, TypeError, subprocess.SubprocessError,
            wizard.Rejected, rollout.Rejected) as error:
        # Потеря ответа БД может означать, что версия уже изменилась.
        # Никакая ошибка не разрешает повторно выполнить внешний запрос.
        problem = {INVALID: 'TARGET_CHANGED', 'AUTHORITY_EXPIRED': 'AUTHORITY_EXPIRED'}.get(str(error))
        if not problem:
            problem = 'RECEIPT_REQUIRED' if item['step'] == 'APPLYING' else 'SERVICE_UNAVAILABLE'
        transition(run, item, 'FAILED', problem=problem)


def cycle(state, connection, folder, target, binding):
    wizard.require(wizard.HEX.fullmatch(target), INVALID)

    def run(template, **args):
        sql = template.format(guard=database.postgres_guard(binding), target=database.sql_text(target), **args)
        return database.execute(state, binding, sql)

    with wizard.lock_directory(folder):
        item = run(READ)
        if item.get('step') in ('REQUESTED', 'APPLYING'):
            wizard.require(wizard.HEX.fullmatch(item['operation']), INVALID)
            process(state, connection, folder, run, item)
            return item['step']
        plan = readiness.snapshot(state, connection)
        wizard.require(identity(plan, binding, folder) == target, INVALID)
        review = readiness.preview(plan)
        if not review.changes:
            return 'CURRENT'
        values = ','.join(map(str, intervals(plan)))
        result = run(OFFER, plan=database.sql_text(review.digest), intervals='ARRAY[' + values + ']')
        # Отказ по привязке, гонка с решением и потеря подтверждения не означают готовность.
        # Следующий цикл обязательно начнётся с чтения, сохраняя принятое решение.
        wizard.require(isinstance(result, dict) and result.get('offered') is True, UNKNOWN)
        return 'READY'
