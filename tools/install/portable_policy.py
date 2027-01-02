"""Операторский переход между фиксированными каталогами RPC через штатные команды поставки."""

from dataclasses import dataclass, field
import json
from pathlib import Path
import re
import subprocess
import time
import uuid

import portable_wizard as wizard
import provider_catalog_rollout as rollout

ACTIONS = {'policy-plan': 'Подготовить шаг', 'policy-apply': 'Выполнить шаг', 'policy-check': 'Сверить результат',
           'policy-diagnose': 'Сверить ротацию новым заданием чтения'}
PROFILES = {
    'SEARCH_AND_ROUTE_DECISIONS_125_127': '125 → 127 · Поиск и маршруты',
    'PROVIDER_ROUTE_DECISION_126_127': '126 → 127 · Маршруты',
    'ROUTES_AND_BACKUP_126_128': '126 → 128 · Маршруты и копия базы',
    'NODE_RETRY_132_133': '132 → 133 · Повтор хода координатора',
    'WORKFLOWS_131_132': '131 → 132 · Автоматизации и доставка итогов',
    'CHAT_ROOMS_130_131': '130 → 131 · Беседы проекта и режим просмотра',
    'CHAT_SHARING_129_130': '129 → 130 · Общий доступ к чатам',
    'INSTALLATION_AVAILABILITY_128_129': '128 → 129 · Готовность служб',
    'INSTALLATION_BACKUP_127_128': '127 → 128 · Копия базы',
}
STEPS = {
    'status': 'Проверить состояние ротации',
    'close': 'Остановить клиентский API',
    'isolate': 'Изолировать трафик API',
    'rotate': 'Опубликовать каталог и начать ротацию',
    'open': 'Запустить API в изоляции',
    'project': 'Сменить политику Control Plane',
    'restore': 'Вернуть клиентский трафик',
}
MAINTENANCE = 'component-api-maintenance'
TRAFFIC = 'component-api-traffic'
ROTATION = 'authority-rotation-transition'
PROJECTION = 'control-plane-policy-projection'
COMMANDS = {
    'status': ROTATION,
    'close': MAINTENANCE,
    'isolate': TRAFFIC,
    'rotate': ROTATION,
    'open': MAINTENANCE,
    'project': PROJECTION,
    'restore': TRAFFIC,
}
INVALID = 'POLICY_PLAN_CHANGED'
UNKNOWN = 'POLICY_OUTCOME_UNKNOWN'
ROLLOUT = 'WORK_CHAT_PROJECTION_ROLLOUT_INCOMPLETE'
HELP = {
    ROLLOUT: ('Control Plane не подтвердил готовность Pod после смены политики. Проверьте реплики Deployment '
              'control-plane, состояние Pod и события вытеснения. В «Политика RPC» сверьте результат шага '
              '«Сменить политику Control Plane». До проверки не возвращайте трафик.'),
}


def restore_failure(raw):
    """В окно попадает только известный код из терминальной строки контролируемого исполнителя."""
    try:
        record = json.loads(raw.rstrip().splitlines()[-1], object_pairs_hook=wizard.unique_fields)
        if record == {'status': 'FAIL_OR_UNKNOWN', 'code': ROLLOUT}:
            return ROLLOUT
    except (ValueError, TypeError, IndexError, UnicodeError, RecursionError, wizard.Rejected):
        pass
    return UNKNOWN


@dataclass(frozen=True)
class Review:
    step: str
    summary: str
    digest: str
    applied: bool = False


def invoke(argv, *, env=None):
    """Сырой вывод CLI с конфигурацией установки не передаётся в окно и журналы."""
    try:
        return subprocess.run(
            argv,
            cwd=wizard.ROOT, env=env,
            stdin=subprocess.DEVNULL,
            timeout=420,
            stdout=subprocess.PIPE,
            stderr=subprocess.DEVNULL,
            check=True,
        ).stdout
    except (OSError, subprocess.SubprocessError):
        raise wizard.Rejected(UNKNOWN) from None


def fingerprint(record):
    return wizard.checksum(
        json.dumps(record, ensure_ascii=False, sort_keys=True, separators=(',', ':'), allow_nan=False).encode()
    )


def live_target(state):
    """Фиксирует один состав объектов для API и ротации без ручного переноса UID."""
    install = rollout.read(state, 'configmap/kodex-installation-profile')
    resources = []
    for kind, name in [
        ('Deployment', 'control-api-gateway'),
        ('Service', 'control-api-gateway'),
        ('Deployment', 'control-plane'),
        ('Deployment', 'internal-rpc-authority-publisher'),
        ('ConfigMap', 'internal-rpc-authority-publisher-target-registry'),
        ('ConfigMap', 'kodex-platform-endpoints'),
    ]:
        obj = rollout.read(state, kind.lower() + '/' + name)
        meta = obj['metadata']
        wizard.require(
            obj['kind'] == kind
            and meta['name'] == name
            and meta['namespace'] == rollout.NAMESPACE
            and not meta.get('deletionTimestamp')
            and rollout.valid_uid(meta['uid']),
            INVALID,
        )
        resources.append(dict(apiVersion=obj['apiVersion'], kind=kind, name=name, uid=meta['uid']))
    return dict(
        schema='kodex.portable-runner-target/v1',
        context=state.context,
        **rollout.target(state),
        installationUID=install['metadata']['uid'],
        installationSHA256=fingerprint(install['data']),
        resources=resources,
    )


def bind(target, root, config, connection, profile, pinned):
    revision = invoke(['git', 'rev-parse', 'HEAD']).decode().strip()
    wizard.require(
        re.fullmatch('[a-f0-9]{40}', revision)
        and not invoke(['git', 'status', '--porcelain', '--untracked-files=no']),
        INVALID,
    )
    wizard.require(profile in PROFILES, INVALID)
    directory = root / ('rpc-' + profile.rsplit('_', 1)[1])
    directory.mkdir(mode=0o700, exist_ok=True)
    wizard.private_directory(directory)
    stamp = dict(
        revision=revision,
        source=str(wizard.ROOT),
        profile=profile,
        connection=connection,
        kubeconfig=config['kubeconfig'],
        target=fingerprint(target),
    )
    for filename, value in [('binding', stamp), ('target', target)]:
        path = directory / (filename + '.json')
        if not path.exists():
            wizard.write_json(path, value)
        wizard.require(wizard.read_json(path) == value, INVALID)
    return Transition(directory, revision, config, profile, target['clusterUID'],
                      wizard.connection_environment(pinned['kubeconfig'], connection))


@dataclass(frozen=True)
class Transition:
    root: Path
    revision: str
    config: dict
    profile: str
    cluster: str
    environment: dict = field(repr=False)

    def invoke(self, args):
        return invoke(args, env=self.environment)

    def path(self, step, evidence=False):
        return self.root / (step + ('.jsonl' if evidence else '.json'))

    def pair(self, prefix, step):
        return [f'--{prefix}-plan', self.path(step), f'--{prefix}-evidence', self.path(step, True)]

    def command(self, step, mode, *, prefix=None, digest=None, fresh=None):
        tool = COMMANDS[step]
        name = prefix or step
        planning = mode == 'plan'
        args = [
            'node',
            wizard.ROOT / 'tools/release' / (tool + '.mjs'),
            mode,
            '--context',
            self.config['context'],
            '--kubeconfig',
            self.config['kubeconfig'],
        ]
        if tool in (MAINTENANCE, TRAFFIC):
            args += ['--plan', self.path(name)]
            if planning:
                args += ['--target', self.path('target'), '--action', step]
            else:
                args += ['--evidence', self.path(name, True)]
                if mode == 'apply':
                    wizard.require(re.fullmatch('[a-f0-9]{64}', digest or ''), INVALID)
                    args += ['--approved-plan-sha', digest]
            if step != 'close':
                args += self.pair('closed', 'close')
            if step in ('open', 'restore'):
                args += self.pair('isolation', 'isolate')
            if tool == TRAFFIC:
                args += ['--policy-transition', self.profile]
            if step == 'restore' and mode != 'status':
                wizard.require(fresh, INVALID)
                args += (
                    self.pair('authority', 'rotate')
                    + self.pair('authority-status', fresh)
                    + ['--await-authority-status', 'true']
                )
        elif planning:
            args += [
                '--portable-target',
                self.path('target'),
                '--policy-transition',
                self.profile,
                '--output',
                self.path(name),
            ]
            if tool == ROTATION:
                args += ['--source', wizard.ROOT, '--revision', self.revision, '--action', step]
            if step != 'status':
                args += self.pair('maintenance', 'close') + self.pair('traffic', 'isolate')
        else:
            args += ['--plan', self.path(name)]
            if mode != 'observe' or tool == PROJECTION:
                args += ['--evidence', self.path(name, True)]
            if mode == 'apply':
                code = {
                    'SEARCH_AND_ROUTE_DECISIONS_125_127': 'SEARCH-AND-ROUTES',
                    'PROVIDER_ROUTE_DECISION_126_127': 'ROUTE-DECISION',
                    'ROUTES_AND_BACKUP_126_128': 'ROUTES-AND-BACKUP',
                    'INSTALLATION_BACKUP_127_128': 'BACKUP',
                    'NODE_RETRY_132_133': 'NODE-RETRY',
                    'WORKFLOWS_131_132': 'WORKFLOWS',
                    'CHAT_ROOMS_130_131': 'ROOMS',
                    'CHAT_SHARING_129_130': 'SHARING',
                    'INSTALLATION_AVAILABILITY_128_129': 'AVAILABILITY',
                }[self.profile]
                args += ['--confirm', 'APPLY-' + code + ('-AUTHORITY' if tool == ROTATION else '-PROJECTION')]
        return list(map(str, args))

    def status_job(self, name, *, save):
        """Разрешён только новый запрос чтения. При потере ответа не повторяем создание."""
        result = json.loads(self.invoke(self.command('status', 'apply', prefix=name)))
        job = result.get('jobUID')
        wizard.require(rollout.valid_uid(job), UNKNOWN)
        deadline = time.monotonic() + 70
        while result['phase'] == 'RUNNING' and time.monotonic() < deadline:
            time.sleep(1)
            result = json.loads(self.invoke(self.command('status', 'observe', prefix=name)))
            wizard.require(result.get('jobUID') == job, UNKNOWN)
            if save and result['phase'] == 'SUCCEEDED':
                result = json.loads(self.invoke(self.command('status', 'resume', prefix=name)))
        wizard.require(result.get('jobUID') == job and result['phase'] == 'SUCCEEDED', UNKNOWN)
        return result['state']

    def fresh_status(self, name):
        """Сохраняет подтверждение именно той Job, которую ждёт проверка трафика."""
        wizard.require(self.status_job(name, save=True)['operationStatus'] == 'RETIRED', UNKNOWN)

    def diagnose(self, review):
        """Сбой наблюдателя не меняет операцию. Отдельная сверка не даёт разрешения на возврат трафика."""
        wizard.require(review.step == 'rotate' and review.applied, INVALID)
        plan = self.record('rotate')
        operation = plan.get('ownerOperationID')
        wizard.require(fingerprint(plan) == review.digest and rollout.valid_uid(operation), INVALID)
        name = 'diagnostic-' + uuid.uuid4().hex
        self.invoke(self.command('status', 'plan', prefix=name))
        check = self.record(name)
        wizard.require(check['action'] == 'status' and all(
            check[key] == plan[key] for key in ('context', 'kubeconfig', 'source', 'revision', 'namespaceUID')
        ), INVALID)
        # Точно как verifyCatalogTransition в CLI, у объекта среды может измениться resourceVersion.
        observed = check['policyTransition']
        observed['environment']['evidence']['resourceVersion'] = plan['policyTransition']['environment']['evidence']['resourceVersion']
        wizard.require(fingerprint(observed) == fingerprint(plan['policyTransition']), INVALID)
        state = self.status_job(name, save=False)
        wizard.require(state.get('operationId') == operation, UNKNOWN)
        actual, expected = state.get('actualReadbackCount'), state.get('expectedReadbackCount')
        wizard.require(type(actual) is int and actual >= 0 and type(expected) is int and expected > 0, UNKNOWN)
        if state.get('operationStatus') == 'RETIRED':
            wizard.require(actual >= expected, UNKNOWN)
            message = 'Ротация завершена. Проверьте готовность получателей.'
        else:
            message = 'Завершение ротации пока не подтверждено.'
        return Review(review.step, f'{message} Подтверждений {actual}, требуется {expected}.\n'
                      'Возврат трафика требует отдельной проверки.', review.digest, True)

    def record(self, name):
        return json.loads(wizard.read_file(self.path(name), 8 << 20, private=True), object_pairs_hook=wizard.unique_fields)

    def restore(self, mode, digest):
        # Новый status нужен и при проверке, и при применении. Не расходуем окно
        # свежести на предварительный обход Pod и EndpointSlice.
        name = 'status-' + uuid.uuid4().hex
        self.invoke(self.command('status', 'plan', prefix=name))
        intent = wizard.read_json(self.path(name))['intentID']
        args = self.command('restore', mode, digest=digest, fresh=name)
        deadline = time.monotonic() + 420
        started = False
        with subprocess.Popen(
            args, cwd=wizard.ROOT, env=self.environment, stdin=subprocess.DEVNULL,
            stdout=subprocess.PIPE, stderr=subprocess.PIPE
        ) as process:
            try:
                while time.monotonic() < deadline:
                    try:
                        output, diagnostic = process.communicate(timeout=0.5)
                    except subprocess.TimeoutExpired as e:
                        if not started and waiting(e.stderr, intent):
                            started = True
                            self.fresh_status(name)
                        continue
                    if process.returncode:
                        raise wizard.Rejected(restore_failure(diagnostic or b""))
                    return output
                raise wizard.Rejected(UNKNOWN)
            finally:
                if process.poll() is None:
                    process.kill()
                    process.communicate()

    def run(self, step, mode, digest=None):
        if step == 'restore' and mode != 'status':
            return self.restore(mode, digest)
        return self.invoke(self.command(step, mode, digest=digest))

    def review(self, step):
        plan = self.path(step)
        tool = COMMANDS[step]
        if step == 'close' and not self.path(step, True).exists():
            args = self.command('status', 'plan', prefix='preflight-' + uuid.uuid4().hex)
            self.invoke([*args, '--check-predecessor', 'true'])
        if not plan.exists():
            wizard.require(not self.path(step, True).exists(), INVALID)
            output = self.run(step, 'plan')
            if tool in (MAINTENANCE, TRAFFIC):
                result = json.loads(output)
                wizard.require(
                    result['status'] == 'PLAN_ONLY'
                    and result['action'] == step
                    and result['planSHA256'] == fingerprint(wizard.read_json(plan)),
                    INVALID,
                )
        record = self.record(step)
        if tool in (MAINTENANCE, TRAFFIC):
            wizard.require(
                record['sourceSHA'] == self.revision and record['target'] == wizard.read_json(self.path('target')),
                INVALID,
            )
            if tool == TRAFFIC:
                wizard.require(record['authorityTransition'] == self.profile, INVALID)
        else:
            binding = record['policyTransition']
            wizard.require(
                record['revision'] == self.revision
                and record['source'] == str(wizard.ROOT)
                and record['context'] == self.config['context']
                and record['kubeconfig'] == self.config['kubeconfig']
                and binding['profile'] == self.profile
                and binding['targetProfile'] == wizard.read_json(self.path('target')),
                INVALID,
            )
        if tool != PROJECTION:
            wizard.require(record['action'] == step, INVALID)
        else:
            wizard.require(record['kind'] == 'CP_CATALOG_POLICY_PROJECTION', INVALID)
        digest = fingerprint(record)
        existing = self.path(step, True).exists()
        label = 'Сохранённый журнал · сначала сверьте результат' if existing else 'План подготовлен'
        return Review(
            step,
            f'{STEPS[step]} · {PROFILES[self.profile]}\n{self.config["context"]} · {self.cluster}\n'
            f'План · {digest}\n{label}',
            digest,
            existing,
        )

    def execute(self, action, step, prior):
        exists = self.path(step).exists()
        wizard.require(action == 'policy-plan' or exists, INVALID)
        review = self.review(step)
        if action == 'policy-plan':
            return review
        if action == 'policy-diagnose':
            return self.diagnose(review)
        tool = COMMANDS[step]
        if action == 'policy-check':
            wizard.require(review.applied, INVALID)
            mode = 'status' if tool in (MAINTENANCE, TRAFFIC) else 'observe'
        else:
            wizard.require(
                prior and prior.step == step and prior.digest == review.digest and prior.applied == review.applied,
                INVALID,
            )
            mode = 'apply'
            if review.applied:
                if tool in (MAINTENANCE, TRAFFIC):
                    readback = json.loads(self.run(step, 'status'))
                    if readback['state'] != 'BEFORE':
                        return outcome(review, readback)
                else:
                    mode = 'resume'
        return outcome(review, json.loads(self.run(step, mode, review.digest)))


def waiting(stderr, intent):
    for line in (stderr or b'').splitlines():
        try:
            if json.loads(line) == {'status': 'WAITING_FOR_AUTHORITY_STATUS', 'intentID': intent}:
                return True
        except (ValueError, UnicodeError):
            continue
    return False


def outcome(review, result):
    step = review.step
    summary = review.summary.rsplit('\n', 1)[0]
    if step in ('status', 'rotate'):
        wizard.require(result['phase'] in ('SUCCEEDED', 'RUNNING'), UNKNOWN)
        current = result.get('state') or {}
        if result['phase'] == 'RUNNING':
            message = 'Задание выполняется. Повторите сверку.'
        elif current.get('operationStatus') == 'RETIRED':
            message = 'Ротация завершена. Проверьте готовность получателей.'
        else:
            message = 'Задание обработано. Для текущей фазы нужна свежая проверка ротации.'
    elif step == 'project':
        wizard.require(result['status'] == 'APPLIED', UNKNOWN)
        message = 'Проекция назначена. Дождитесь готовности Control Plane.'
    else:
        state = result['state']
        states = {'close': 'CLOSED', 'open': 'OPEN', 'isolate': 'ISOLATED', 'restore': 'RESTORED'}
        wizard.require(state in ('BEFORE', 'CONVERGING', states[step]), UNKNOWN)
        message = {
            'BEFORE': 'Изменения не применены. Проверьте план перед повтором.',
            'CONVERGING': 'Ожидание реплик. Повторите сверку.',
            'CLOSED': 'Клиентский API остановлен. Продолжите изоляцию.',
            'ISOLATED': 'Сервис изолирован. Можно готовить ротацию.',
            'OPEN': 'Реплики запущены. Сервис пока изолирован.',
            'RESTORED': 'Параметры сервиса восстановлены. Проверьте доступ через браузер.',
        }[state]
    return Review(step, summary + '\n' + message, review.digest, True)


def execute(action, fields, prior):
    profile, step = fields['policy_profile'], fields['policy_step']
    wizard.require(action in ACTIONS and profile in PROFILES and step in STEPS, INVALID)
    base = wizard.path_of(fields['state'])
    wizard.private_directory(base)
    config = dict(context=fields['context'], kubeconfig=fields['kubeconfig'])
    wizard.require(base.resolve() == base and wizard.CONTEXT_NAME.fullmatch(config['context']), INVALID)
    with wizard.lock_directory(base), wizard.sealed_connection(config) as (pinned, connection):
        wizard.require_static_connection(pinned)
        target = live_target(rollout.State(config['context'], pinned['kubeconfig']))
        result = bind(target, base, config, connection, profile, pinned).execute(action, step, prior)
        # Не подтверждаем результат, если за время операции подменили источник или связанные файлы TLS.
        with wizard.sealed_connection(config) as (_, current):
            wizard.require(current == connection, UNKNOWN)
        return result
