"""Локальное управление обработчиком проверенных маршрутов, без удалённого запуска команд."""

from pathlib import Path
import re
import subprocess
import sys
import time

import portable_wizard as wizard

ACTIONS = {
    'routes-start': 'Включить публикацию',
    'routes-status': 'Проверить состояние',
    'routes-stop': 'Остановить публикацию',
}
HELP = {
    'IDLE': 'Ожидание заявок.',
    'RETRY': 'Сверка не завершена. Проверьте подключение и доступность служб. Повтор через 30 секунд.',
    'CHECK_FAILED': 'Не пройдена проверка. Причина доступна в заявке.',
    'RECOVERY_REQUIRED': 'Требуется сверка результата изменения.',
    'SUBMITTED': 'Прежний план утратил силу. После новой проверки потребуется повторное решение.',
    'PUBLISHED': 'Маршрут опубликован.',
    'VERIFIED': 'Заявка готова к рассмотрению.',
    'AWAITING_READBACK': 'Ожидание подтверждения от служб.',
}


def unit_name(directory, context):
    return 'kodex-provider-routes-' + wizard.checksum((str(directory) + '\0' + context).encode())[:24] + '.service'


def command(args):
    """Не передаёт дочернему процессу ввод и не возвращает текст ошибок с данными оператора."""
    try:
        return subprocess.run(args, stdin=subprocess.DEVNULL, capture_output=True, timeout=30, check=False)
    except (OSError, subprocess.SubprocessError):
        raise wizard.Rejected('ROUTE_SERVICE_UNAVAILABLE') from None


INVOCATION = re.compile('[0-9a-f]{32}')


def unit_invocation(unit, run, error):
    """Идентификатор меняется при каждом старте, даже для одного имени и выпуска."""
    result = run(['systemctl', '--user', 'show', '--property=LoadState',
                      '--property=ActiveState', '--property=InvocationID', unit])
    wizard.require(result.returncode in (0, 4), error)
    values = {}
    wizard.require(result.stdout.isascii(), error)
    for line in result.stdout.decode('ascii').splitlines():
        key, sep, value = line.partition('=')
        wizard.require(sep and key in ('ActiveState', 'LoadState', 'InvocationID') and key not in values, error)
        values[key] = value
    if values.get('LoadState') == 'not-found' and values.get('ActiveState') == 'inactive':
        return None
    token = values.get('InvocationID', '')
    wizard.require(result.returncode == 0 and values.get('LoadState') == 'loaded' and values.get('ActiveState') == 'active'
                   and INVOCATION.fullmatch(token) and token != '0' * 32, error)
    return token


def checked_release(run, error):
    import provider_catalog_rollout as rollout

    result = run(['git', '-C', str(wizard.ROOT), 'rev-parse', 'HEAD'])
    wizard.require(result.returncode == 0, error)
    wizard.require(result.stdout.isascii(), error)
    source = result.stdout.decode('ascii').strip()
    try:
        rollout.source_identity(source)
    except (rollout.Rejected, OSError, subprocess.SubprocessError):
        raise wizard.Rejected(error) from None
    return source


def service(action, fields):
    wizard.require(action in ACTIONS, 'UNKNOWN_OPERATION')
    base = wizard.path_of(fields['state'])
    wizard.private_directory(base)
    context = fields['context']
    wizard.require(wizard.CONTEXT_NAME.fullmatch(context), 'INVALID_KUBERNETES_CONTEXT')
    folder = base / ('provider-routes-' + wizard.checksum(context.encode())[:16])
    unit = unit_name(folder, context)
    control = ['systemctl', '--user']
    if action == 'routes-stop':
        result = command([*control, 'stop', unit])
        wizard.require(result.returncode == 0, 'ROUTE_SERVICE_STOP_UNKNOWN')
        return 'Обработчик остановлен. Журнал и принятые решения сохранены.'
    if action == 'routes-status':
        error = 'ROUTE_SERVICE_UNAVAILABLE'
        token = unit_invocation(unit, command, error)
        if token is None:
            return 'Обработчик не запущен.'
        wizard.private_directory(folder)
        if not (folder / 'status.json').exists():
            return 'Ожидание первой проверки.'
        record = wizard.read_json(folder / 'status.json')
        source = checked_release(command, 'ROUTE_TARGET_UNAVAILABLE')
        wizard.require(unit_invocation(unit, command, error) == token, error)
        if not (isinstance(record, dict) and record.get('invocation') == token and record.get('source') == source
                and type(record.get('updated')) is int and 0 <= time.time() - record['updated'] < 300
                and isinstance(record.get('step'), str)):
            return ('Процесс работает, свежего подтверждения нет. Проверьте соединение и права. '
                    'После обновления остановите обработчик и включите публикацию из текущего выпуска.')
        return HELP.get(record['step'], 'Выполняется поэтапное обновление каталога.')
    import provider_catalog_rollout as rollout
    from deployment_profile import Rejected
    from provider_catalog_online import next_publication, publication_plan, require_rolling

    config = dict(context=context, kubeconfig=fields['kubeconfig'])
    folder.mkdir(mode=0o700, exist_ok=True)
    wizard.private_directory(folder)
    source = checked_release(command, 'ROUTE_TARGET_UNAVAILABLE')
    try:
        with wizard.sealed_connection(config) as (pinned, _):
            state = rollout.State(context, pinned['kubeconfig'])
            identity = {'context': context, **rollout.target(state)}
            if (folder / 'installation.json').exists():
                wizard.require(wizard.read_json(folder / 'installation.json') == identity, 'ROUTE_TARGET_CHANGED')
            binding = rollout.postgres_binding(state)
            active = next_publication(state, binding)
            if not active:
                for deployment in rollout.snapshot(state)[0].values():
                    require_rolling(deployment)
            else:
                publication_plan(state, source, folder, binding, active)
            if not (folder / 'installation.json').exists():
                rollout.write_durable(folder / 'installation.json', rollout.compact(identity))
    except (Rejected, OSError, ValueError, subprocess.SubprocessError):
        raise wizard.Rejected('ROUTE_TARGET_UNAVAILABLE') from None
    result = command(
        [
            'systemd-run',
            '--user',
            '--quiet',
            '--collect',
            '--unit=' + unit,
            '--service-type=exec',
            '--expand-environment=no',
            '--property=Restart=on-failure',
            '--property=RestartSec=30s',
            '--property=UMask=0077',
            '--property=NoNewPrivileges=yes',
            '--property=PrivateTmp=yes',
            '--',
            sys.executable,
            '-B',
            str(Path(rollout.__file__).resolve()),
            'serve',
            '--source-sha',
            source,
            '--context',
            context,
            '--kubeconfig',
            config['kubeconfig'],
            '--state-directory',
            str(folder),
        ]
    )
    wizard.require(result.returncode == 0, 'ROUTE_SERVICE_START_UNKNOWN')
    return 'Запуск запрошен. Проверьте состояние после первого цикла.'
