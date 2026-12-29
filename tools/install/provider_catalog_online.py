"""Последовательная публикация одобренных добавлений к действующему каталогу без остановки сервисов."""

import json
import local_model_network as lan
import os
import subprocess

import jsonschema
import yaml
import time
from urllib.parse import urlsplit

from deployment_profile import Rejected, require
import model_provider_tls_proof as tls
import provider_catalog_request as requests
import provider_catalog_rollout as rollout
import provider_route_review as review
from provider_sandbox_transition import Fence, POSTGRES_IDENTITY_SQL, postgres_command

STEPS = {
    'catalog': 'CATALOG',
    'egress-gateway': 'EGRESS',
    'secret-broker': 'BROKER',
    'control-plane': 'CONTROL_PLANE',
}
READY = {'egress-gateway': 'SERVED', 'secret-broker': 'MOUNTED_AND_READY', 'control-plane': 'MOUNTED_AND_READY'}


class PublicationFence(Fence):
    """Сериализует выпуск с обслуживанием. Заявки и действующие сеансы не блокируются."""

    def acquire(self):
        self.send("""BEGIN;
SET LOCAL lock_timeout='1s';
SET LOCAL statement_timeout='5s';
SET LOCAL idle_in_transaction_session_timeout='30s';
SELECT pg_try_advisory_xact_lock(7410616832235727);
SELECT pg_backend_pid();
SELECT NOT enabled FROM control_plane.installation_maintenance WHERE singleton FOR SHARE;
""")
        require(self.line() == b't', 'PROVIDER_PUBLICATION_BUSY')
        self.pid = int(self.line())
        require(self.pid > 0 and self.line() == b't', 'PROVIDER_PUBLICATION_ONLINE_REQUIRED')


def next_publication(state, binding):
    """Сначала завершает начатое изменение. Заявки старого операторского пути не перехватываются."""
    sql = f"""
BEGIN READ ONLY;
SET LOCAL statement_timeout = '5s';
SELECT coalesce((SELECT jsonb_build_object('ref',r.ref,'sha',r.plan_sha256,
                      'expired',v.expires_at<=clock_timestamp())
  FROM control_plane.model_provider_route_registrations r
  JOIN control_plane.owner_claim_contracts c ON c.organization_id=r.organization_id
       AND c.stable_key='installation-owner' AND c.state='CLAIMED'
  JOIN control_plane.provider_route_reviews v ON v.request_id=r.id AND v.plan_sha256=r.plan_sha256
       AND v.catalog_sha256=r.catalog_sha256 AND v.registration_sha256=r.registration_sha256
       AND v.cluster_uid=r.cluster_uid AND v.namespace_uid=r.namespace_uid
  WHERE {requests.postgres_guard(binding)} AND r.decided_by IS NOT NULL
    AND r.state IN ('APPROVED','APPLYING','RECONCILIATION_REQUIRED')
  ORDER BY (r.state='APPROVED'),r.updated_at,r.ref LIMIT 1),'{{}}'::jsonb);
ROLLBACK;
"""
    value = requests.execute(state, binding, sql)
    if value:
        require(
            set(value) == {'ref', 'sha', 'expired'}
            and requests.REQUEST_REF.fullmatch(value['ref'])
            and requests.HEX_SHA.fullmatch(value['sha'])
            and type(value['expired']) is bool,
            'PROVIDER_PUBLICATION_HEAD_INVALID',
        )
    return value


def progress(state, plan, sha, request, step, problem=''):
    """Пишет только безопасный этап текущего плана. Решение и версия заявки меняются отдельной командой."""
    text = requests.sql_text
    require(
        step in (*STEPS.values(), 'VERIFYING', 'RECOVERY_REQUIRED')
        and problem in ('', *review.PROBLEMS),
        'PROVIDER_PUBLICATION_STEP_INVALID',
    )
    sql = f"""
BEGIN;
SET LOCAL statement_timeout = '5s';
WITH updated AS (
 UPDATE control_plane.provider_route_reviews v SET step={text(step)},problem={text(problem)}
 FROM control_plane.model_provider_route_registrations r
 JOIN control_plane.owner_claim_contracts c ON c.organization_id=r.organization_id
   AND c.stable_key='installation-owner' AND c.state='CLAIMED'
 WHERE {requests.postgres_guard(plan['postgres'])} AND r.id=v.request_id
 AND r.ref={text(plan['requestRef'])} AND r.version={request['version']} AND r.decided_by IS NOT NULL
 AND r.state IN ('APPLYING','RECONCILIATION_REQUIRED') AND r.registration_sha256=v.registration_sha256
 AND r.plan_sha256=v.plan_sha256 AND r.plan_sha256={text(sha)}
 AND r.catalog_sha256=v.catalog_sha256 AND r.cluster_uid=v.cluster_uid AND r.namespace_uid=v.namespace_uid
 RETURNING v.step
)
SELECT jsonb_build_object('step',(SELECT step FROM updated));
COMMIT;
"""
    require(requests.execute(state, plan['postgres'], sql) == {'step': step}, 'PROVIDER_PUBLICATION_STEP_DRIFT')


def route(plan):
    catalog = rollout.installer.validate_configuration(
        rollout.exact_json(plan['catalog']['data']['provider.json'])
    )
    return next(
        provider
        for provider in catalog['providers']
        if 'opencode-' + provider['provider_id'] == plan['definitionKey']
    )


def verify_network(plan):
    """Повторно проверяет TLS и все адреса. Ротация адресов требует отдельного решения."""
    provider = route(plan)
    pins = provider['address_cidrs']
    endpoint = provider['base_url']
    require(tls.resolve_registration_pins(endpoint) == pins, 'PROVIDER_DNS_CHANGED')
    if endpoint.startswith('http://'):
        return
    context = tls.tls_context()
    deadline = time.monotonic() + tls.TLS_TOTAL_TIMEOUT_SECONDS
    for pin in pins:
        tls.verify_pin(context, urlsplit(endpoint).hostname, pin, deadline)
    require(tls.resolve_registration_pins(endpoint) == pins, 'PROVIDER_DNS_CHANGED')


MIN_READY = 10


def require_rolling(deployment):
    spec = deployment['spec']
    strategy = spec.get('strategy', {})
    rolling = strategy.get('rollingUpdate', {})
    surge = rolling.get('maxSurge')
    require(
        spec.get('replicas', 0) > 0
        and not spec.get('paused')
        and strategy.get('type') == 'RollingUpdate'
        and rolling.get('maxUnavailable') in (0, '0%')
        and type(surge) is int
        and surge > 0
        and spec.get('minReadySeconds', 0) >= MIN_READY,
        'PROVIDER_PUBLICATION_ROLLING_STRATEGY_REQUIRED',
    )


def begin(state, plan, sha, request, expired):
    """Проверяет исходное состояние до первого эффекта. Изменённый каталог требует нового решения."""
    if not expired:
        deployments, resource, raw, _, _ = rollout.snapshot(state)
        if (
            resource['metadata']['uid'] == plan['priorCatalog']['uid']
            and rollout.digest(raw.encode()) == plan['priorCatalog']['sha256']
            and all(
                plan['deployments'][key]['before'] == rollout.deployment_seal(value)
                and plan['deployments'][key]['uid'] == value['metadata']['uid']
                for key, value in deployments.items()
            )
        ):
            for deployment in deployments.values():
                require_rolling(deployment)
            try:
                verify_network(plan)
                provider = route(plan)
                if provider['base_url'].startswith('http://'):
                    lan.check_cluster(state, provider['address_cidrs'])
            except Rejected as exc:
                if review.failure(exc) not in ('TARGET_CHANGED', 'DNS_FAILED', 'ADDRESS_DENIED', 'TLS_FAILED'):
                    raise
            else:
                return rollout.transition(state, plan, sha, request, 'begin')
    return rollout.transition(state, plan, sha, request, 'invalidate')


JOURNAL_DRIFT = 'PROVIDER_PUBLICATION_JOURNAL_DRIFT'


def journal(path, sha):
    """Подтверждённые этапы составляют префикс плана, намерение относится ровно к следующему шагу."""
    if not path.exists():
        return dict(plan=sha, observed=[], intent=None, uid=None)
    try:
        value = rollout.exact_json(rollout.bootstrap_completion.private_bytes(path, 4096))
        require(isinstance(value, dict) and set(value) - {'started'} == {'plan', 'observed', 'intent', 'uid'},
                JOURNAL_DRIFT)
        observed, intent = value['observed'], value['intent']
        require(
            value['plan'] == sha and isinstance(observed, list) and observed == list(STEPS)[:len(observed)]
            and (rollout.valid_uid(value['uid']) if observed else value['uid'] is None)
            and ('started' not in value or type(value['started']) is int and value['started'] > 0),
            JOURNAL_DRIFT,
        )
        if intent is not None:
            require(
                isinstance(intent, dict) and set(intent) == {'step', 'version'} and 'started' in value
                and len(observed) < len(STEPS) and intent['step'] == list(STEPS)[len(observed)],
                JOURNAL_DRIFT,
            )
            version = intent['version']
            if observed:
                require(isinstance(version, str) and version, JOURNAL_DRIFT)
            else:
                require(version is None, JOURNAL_DRIFT)
    except (ValueError, RecursionError):
        raise Rejected(JOURNAL_DRIFT) from None
    return value


def ready_for_write(state, plan, observed):
    """После пробного запроса проверяет также службы, которые ещё используют исходный каталог."""
    deployments = {name: rollout.read(state, 'deployment.apps/' + name) for name in rollout.COMPONENTS}
    for name, deployment in deployments.items():
        pin = plan['deployments'][name]
        revision = 'after' if name in observed else 'before'
        require(
            deployment['metadata']['uid'] == pin['uid'] and rollout.deployment_seal(deployment) == pin[revision],
            'PROVIDER_PUBLICATION_PREIMAGE_DRIFT',
        )
        require_rolling(deployment)
    try:
        cohort = rollout.read_cohort(state, deployments)
        digest = (rollout.digest(plan['catalog']['data']['provider.json'].encode())
                  if 'egress-gateway' in observed else plan['priorCatalog']['sha256'])
        for name, deployment in deployments.items():
            facts = deployment['metadata']
            if cohort[name][:2] != (facts['uid'], facts['resourceVersion']):
                return False
            if not rollout.consumer_ready(state, name, cohort[name][3], digest, plan['basePolicy']['digest']):
                return False
        return rollout.read_cohort(state, deployments) == cohort
    except Rejected as exc:
        if str(exc) not in ('LIVE_WORKLOAD_NOT_READY', 'PROVIDER_PROBE_WORKLOAD_NOT_READY'):
            raise
        return False


def verify_catalog_uid(state, plan, log):
    """Пересозданный ConfigMap не наследует подтверждение прежнего объекта даже при тех же байтах."""
    if log['observed']:
        current, raw, _ = rollout.live_catalog(state, plan['catalog']['metadata']['name'])
        require(
            current['metadata']['uid'] == log['uid'] and raw == plan['catalog']['data']['provider.json'],
            'PROVIDER_PUBLICATION_CATALOG_DRIFT',
        )


def observe_publication(state, plan, sha, path, request, expected_log=None):
    """Сверяет план, журнал и работающие реплики, в том числе повторно после проверки DNS и TLS."""
    try:
        log = journal(path, sha)
        require(expected_log is None or log == expected_log, JOURNAL_DRIFT)
        require(request['state'] != 'RECONCILIATION_REQUIRED' or log['intent'] is not None, JOURNAL_DRIFT)
        receipt = rollout.observed_catalog(state, plan, sha, staged=not plan['replay'], online=True)
        verify_catalog_uid(state, plan, log)
        for name in log['observed'][1:]:
            require(receipt['components'][name]['state'] in (READY[name], 'AWAITING_READBACK'),
                    'PROVIDER_PUBLICATION_OBSERVED_DRIFT')
        return log, receipt
    except (Rejected, OSError, subprocess.SubprocessError) as error:
        progress(state, plan, sha, request, 'RECOVERY_REQUIRED', review.failure(error))
        raise


def update(state, plan, sha, path, request, fence):
    """Один CAS за цикл. После неизвестной записи разрешены только её точная сверка либо условный повтор."""
    recovering = request['state'] == 'RECONCILIATION_REQUIRED'
    require(recovering or request['state'] == 'APPLYING', 'PROVIDER_PUBLICATION_REQUEST_NOT_APPLYING')
    log, receipt = observe_publication(state, plan, sha, path, request)
    observed = log['observed']
    provider = route(plan)
    if provider['base_url'].startswith('http://'):
        verify_network(plan)
        require(rollout.request_for_plan(state, plan, sha) == request, 'PROVIDER_PUBLICATION_PREIMAGE_DRIFT')
        lan.ensure_policy(state, provider, rollout.NAMESPACE, fence)
    if observed and receipt['state'] == 'AWAITING_READBACK':
        # Первая смена проекции тоже требует подтверждения, даже когда раньше сверили только сам каталог.
        waiting = log['intent']['step'] if log['intent'] else observed[-1]
        age = time.time() - log.get('started', 0)
        progress(state, plan, sha, request, 'RECOVERY_REQUIRED' if recovering else STEPS[waiting],
                 'COMPONENT_UNAVAILABLE' if recovering or age > 120 else '')
        return {'step': 'AWAITING_READBACK'}
    if plan['replay'] or len(observed) == len(STEPS):
        if receipt['state'] != 'PUBLISHED':
            progress(state, plan, sha, request, 'VERIFYING', 'COMPONENT_UNAVAILABLE')
            return {'step': 'AWAITING_READBACK'}
        require(log['intent'] is None and not recovering, JOURNAL_DRIFT)
        try:
            verify_network(plan)
        except (Rejected, OSError, subprocess.SubprocessError) as error:
            progress(state, plan, sha, request, 'VERIFYING', review.failure(error))
            return {'step': 'AWAITING_READBACK'}
        # VERIFYING без причины входит в условие активации PostgreSQL. Его можно записать только
        # после проверки TLS и всех реплик. Во время записи служба могла потерять готовность.
        for recorded in (False, True):
            _, verified = observe_publication(state, plan, sha, path, request, log)
            if verified['state'] != 'PUBLISHED':
                progress(state, plan, sha, request, 'VERIFYING', 'COMPONENT_UNAVAILABLE')
                return {'step': 'AWAITING_READBACK'}
            if not recorded:
                progress(state, plan, sha, request, 'VERIFYING')
        fence.before_write()
        return {'step': rollout.transition(state, plan, sha, request, 'publish', route(plan))['state']}

    step = list(STEPS)[len(observed)]
    pending = 'RECOVERY_REQUIRED' if recovering else STEPS[step]
    args, value, version = rollout.phase_operation(state, plan, step, online=True)
    intent = log['intent']
    if args is None:
        require(step == 'catalog' or intent and intent['step'] == step, 'PROVIDER_PUBLICATION_UNOWNED_TRANSITION')
        if step != 'catalog' and receipt['components'][step]['state'] != READY[step]:
            progress(state, plan, sha, request, pending, 'COMPONENT_UNAVAILABLE')
            return {'step': 'AWAITING_READBACK'}
        if recovering:
            rollout.transition(state, plan, sha, request, 'resume')
        if step == 'catalog':
            log['uid'] = version
        observed.append(step)
        log['intent'] = None
        rollout.private_json(path, log)
        return {'step': 'OBSERVED'}
    expected = dict(step=step, version=version)
    if intent is not None and intent != expected:
        progress(state, plan, sha, request, 'RECOVERY_REQUIRED', 'TARGET_CHANGED')
        raise Rejected('PROVIDER_PUBLICATION_UNKNOWN_PREIMAGE_CHANGED')
    if step != 'catalog':
        require_rolling(rollout.read(state, 'deployment.apps/' + step))
    try:
        state.call([*args, '--dry-run=server'], value)
        ready = ready_for_write(state, plan, observed)
        if ready:
            verify_catalog_uid(state, plan, log)
            require(
                rollout.phase_operation(state, plan, step, online=True) == (args, value, version)
                and rollout.request_for_plan(state, plan, sha) == request,
                'PROVIDER_PUBLICATION_PREIMAGE_DRIFT',
            )
    except (Rejected, OSError, subprocess.SubprocessError) as error:
        progress(state, plan, sha, request, pending, review.failure(error))
        raise
    if not ready:
        progress(state, plan, sha, request, pending, 'COMPONENT_UNAVAILABLE')
        return {'step': 'AWAITING_READBACK'}
    if recovering:
        request = rollout.transition(state, plan, sha, request, 'resume')
    progress(state, plan, sha, request, STEPS[step])
    log['started'] = int(time.time())
    log['intent'] = expected
    rollout.private_json(path, log)
    fence.before_write()
    try:
        state.call(args, value)
    except (Rejected, OSError, subprocess.SubprocessError):
        request = rollout.transition(state, plan, sha, request, 'reconcile')
        progress(state, plan, sha, request, 'RECOVERY_REQUIRED', 'COMPONENT_UNAVAILABLE')
        return {'step': 'RECOVERY_REQUIRED'}
    return {'step': STEPS[step]}


def publication_plan(state, source, directory, binding, head):
    """Проверяет план для запуска службы и цикла. Устаревший план годится только для сброса решения."""
    sha = head['sha']
    plan = rollout.load_plan(directory / (sha + '.json'), sha, state)
    require(plan['requestRef'] == head['ref'] and isinstance(plan['sourceSha'], str)
            and rollout.SOURCE.fullmatch(plan['sourceSha']),
            'PROVIDER_PUBLICATION_REQUEST_DRIFT')
    if plan['sourceSha'] == source and plan['postgres'] == binding:
        return plan, None
    try:
        (directory / (sha + '.progress.json')).lstat()
    except FileNotFoundError:
        approval = requests.request_for_plan(state, plan, sha, invalidation_binding=binding)
        return plan, approval
    raise Rejected(JOURNAL_DRIFT)


def publish_next(state, source, directory):
    """Ограничивает запись одновременно локальным журналом, блокировкой установки и версией владельца."""
    rollout.source_identity(source)
    require(
        directory.is_absolute() and directory.resolve() == directory and tls.CONTEXT_NAME.fullmatch(state.context),
        'PROVIDER_REVIEW_TARGET_REQUIRED',
    )
    with rollout.state_lock(directory):
        binding = rollout.postgres_binding(state)
        head = next_publication(state, binding)
        if not head:
            return {'step': 'IDLE'}
        sha = head['sha']
        plan, obsolete = publication_plan(state, source, directory, binding, head)
        with PublicationFence(postgres_command(state)) as fence:
            with fence.io_lock:
                fence.send(POSTGRES_IDENTITY_SQL)
                require(json.loads(fence.line()) == binding['backend'], 'PROVIDER_PROFILE_POSTGRES_IDENTITY_DRIFT')
            if obsolete is not None:
                # Под блокировкой повторно читаем версию перед штатным переходом
                # с аудитом. Для публикации потребуется новый план и новое решение.
                fence.before_write()
                result = rollout.transition(state, plan, sha, obsolete, 'invalidate', invalidation_binding=binding)
                return {'step': result['state']}
            request = rollout.request_for_plan(state, plan, sha)
            if request['state'] == 'PUBLISHED':
                return {'step': 'PUBLISHED'}
            if request['state'] == 'APPROVED':
                return {'step': begin(state, plan, sha, request, head['expired'])['state']}
            return update(state, plan, sha, directory / (sha + '.progress.json'), request, fence)


def cycle(state, source, directory):
    """Подтверждённое изменение имеет приоритет перед подготовкой следующего плана."""
    result = publish_next(state, source, directory)
    if result['step'] == 'IDLE':
        result = review.check_next(state, source, directory)
    return result


def serve(state, source, directory):
    """Переживает закрытие браузера. Ошибка цикла допускает только новый обход с чтения."""
    import portable_wizard as wizard

    rollout.source_identity(source)
    require(
        directory.is_absolute() and directory.resolve() == directory and tls.CONTEXT_NAME.fullmatch(state.context),
        'PROVIDER_REVIEW_TARGET_REQUIRED',
    )
    wizard.private_directory(directory)
    with wizard.sealed_connection(dict(context=state.context, kubeconfig=str(state.kubeconfig))) as (config, _):
        selected = rollout.State(state.context, config['kubeconfig'])
        identity = {'context': state.context, **rollout.target(selected)}
        pin = directory / 'installation.json'
        with rollout.state_lock(directory):
            if not pin.exists():
                rollout.write_durable(pin, rollout.compact(identity))
            require(
                rollout.exact_json(rollout.bootstrap_completion.private_bytes(pin, 4096)) == identity,
                'PROVIDER_PUBLICATION_TARGET_DRIFT',
            )
        while True:
            try:
                require(
                    {'context': state.context, **rollout.target(selected)} == identity,
                    'PROVIDER_PUBLICATION_TARGET_DRIFT',
                )
                result = cycle(selected, source, directory)
            except (
                OSError,
                ValueError,
                TypeError,
                KeyError,
                IndexError,
                subprocess.SubprocessError,
                wizard.Rejected,
                yaml.YAMLError,
                jsonschema.ValidationError,
            ) as error:
                result = {'step': 'RETRY', 'problem': review.failure(error)}
            rollout.private_json(
                directory / 'status.json',
                {**result, 'updated': int(time.time()), 'source': source,
                 'invocation': os.environ.get('INVOCATION_ID', '')},
            )
            time.sleep({'IDLE': 10, 'RETRY': 30, 'AWAITING_READBACK': 5}.get(result['step'], 1))
