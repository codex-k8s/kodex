"""Подключение приватного каталога оператора к заявкам владельца из Control Center."""

import argparse
from contextlib import ExitStack
import os
import re
import shutil
from pathlib import Path
import subprocess
import sys
import time

import bootstrap_upgrade as upgrade
import maintenance_availability_queue as availability
import maintenance_backup as worker
import maintenance_backup_queue as queue
import portable_wizard as wizard
import provider_catalog_request as database
import provider_catalog_rollout as rollout
from provider_catalog_service import command

ACTIONS = {
    'copies-start': 'Подключить к Control Center',
    'copies-status': 'Проверить подключение',
    'copies-stop': 'Отключить',
}


READINESS = {
    'readiness-start': 'Подключить к Control Center',
    'readiness-status': 'Проверить подключение',
    'readiness-stop': 'Отключить',
}


def target(fields, *, prepare=False):
    """Фиксирует источник и место назначения вне управления браузером."""
    wizard.require(fields['context'] == 'k3d-kodex', 'BACKUP_LOCAL_CONTEXT_REQUIRED')
    base = wizard.path_of(fields['state'])
    wizard.private_directory(base)
    wizard.require(base.resolve() == base, worker.INVALID)
    folder = base / ('control-plane-readiness' if prepare else 'control-plane-backups')
    folder.mkdir(mode=0o700, exist_ok=True)
    wizard.private_directory(folder)
    return folder, dict(state=str(folder), context=fields['context'], kubeconfig=fields['kubeconfig'])


def backup_node(path=None):
    """Фиксирует Node.js оператора даже при другом PATH у пользовательской службы."""
    if path is None:
        path = shutil.which('node')
    wizard.require(path and os.path.isabs(path), 'BACKUP_NODE_REQUIRED')
    node = Path(path).resolve()
    wizard.require(node.is_file() and os.access(node, os.X_OK), 'BACKUP_NODE_REQUIRED')
    try:
        version = command([str(node), '--version'])
    except wizard.Rejected:
        raise wizard.Rejected('BACKUP_NODE_REQUIRED') from None
    wizard.require(version.returncode == 0 and version.stdout.startswith(b'v'), 'BACKUP_NODE_REQUIRED')
    return str(node)


UNKNOWN = 'BACKUP_SERVICE_UNKNOWN'
BUSY = 'BACKUP_SERVICE_BUSY'
RELEASE = 'BACKUP_SERVICE_RELEASE'
INVOCATION = re.compile('[0-9a-f]{32}')


def invocation(unit):
    """Идентификатор меняется при каждом старте, даже для одного имени и выпуска."""
    result = command(['systemctl', '--user', 'show', '--property=LoadState',
                      '--property=ActiveState', '--property=InvocationID', unit])
    wizard.require(result.returncode in (0, 4), UNKNOWN)
    values = {}
    for line in result.stdout.decode('ascii').splitlines():
        key, sep, value = line.partition('=')
        wizard.require(sep and key in ('ActiveState', 'LoadState', 'InvocationID') and key not in values, UNKNOWN)
        values[key] = value
    if values.get('LoadState') == 'not-found' and values.get('ActiveState') == 'inactive':
        return None
    token = values.get('InvocationID', '')
    wizard.require(result.returncode == 0 and values.get('LoadState') == 'loaded' and values.get('ActiveState') == 'active'
                   and INVOCATION.fullmatch(token) and token != '0' * 32, UNKNOWN)
    return token


def release():
    result = command(['git', '-C', str(wizard.ROOT), 'rev-parse', 'HEAD'])
    wizard.require(result.returncode == 0, RELEASE)
    source = result.stdout.decode('ascii').strip()
    try:
        rollout.source_identity(source)
    except (rollout.Rejected, OSError, subprocess.SubprocessError):
        raise wizard.Rejected(RELEASE) from None
    return source


def status(folder, token, source, verify):
    path = folder / 'status.json'
    if not path.exists():
        return 'Ожидание первой проверки запуска. Подключение ещё не подтверждено.'
    record = wizard.read_json(path)
    wizard.require(type(record) is dict, UNKNOWN)
    if record.get('invocation') not in (None, token):
        return 'После перезапуска ещё нет подтверждения. Повторите проверку.'
    if record.get('source') != source or record.get('schema') != upgrade.CURRENT_IMAGE_SCHEMA or not record.get('invocation'):
        return ('Версия исполнителя отличается от выпуска или неизвестна. Дождитесь окончания заявок '
                'и выберите «Подключить к Control Center» для замены службы.')
    if record.get('ready') is True and type(record.get('updated')) is int and 0 <= time.time() - record['updated'] < 120:
        wizard.require(verify() == record.get('target'), 'BACKUP_TARGET_CHANGED')
        return f'Подключено. Выпуск {source[:12]}, поддержка схем по {upgrade.CURRENT_IMAGE_SCHEMA}.'
    return 'Служба запущена без свежего подтверждения. Проверьте подключение, схему базы и состояние заявки.'


def check_target(state, binding, identity, prepare, replacing):
    """До переключения читаем состояние одной установки без продления предложения."""
    table = 'installation_availability' if prepare else 'installation_backup'
    target_sql = database.sql_text(identity)
    result = database.execute(state, binding, f"""
        SELECT json_build_object(
            'matches', b.target_sha256 IS NULL OR b.target_sha256={target_sql},
            'step', b.step,
            'schema', (SELECT max(version_id) FROM public.goose_db_version WHERE is_applied))
        FROM control_plane.owner_claim_contracts o LEFT JOIN control_plane.{table} b USING(organization_id)
        WHERE o.stable_key='installation-owner' AND o.state='CLAIMED' AND {database.postgres_guard(binding)};
    """)
    wizard.require(result.get('matches') is True, 'BACKUP_TARGET_CHANGED')
    wizard.require(prepare or (type(result.get('schema')) is int and result['schema'] in queue.SUPPORTED),
                   'BACKUP_SCHEMA_UNSUPPORTED')
    if replacing:
        wizard.require(result.get('step') in ('READY', 'SUCCEEDED', 'FAILED') or
                       (prepare and 'step' in result and result['step'] is None), BUSY)


def verify_legacy_target(unit, identity):
    # У прежнего status.json нет привязки. Не подменяем цель по имени службы
    # или сообщению оператора и не сохраняем строку запуска.
    result = command(['systemctl', '--user', 'show', '--property=ExecStart', unit])
    targets = re.findall(rb'(?:^|\s)--target\s+([0-9a-f]{64})(?=\s|;|$)', result.stdout)
    wizard.require(result.returncode == 0 and targets == [identity.encode('ascii')], 'BACKUP_TARGET_CHANGED')


def stop(unit, token):
    wizard.require(invocation(unit) == token, UNKNOWN)
    wizard.require(command(['systemctl', '--user', 'stop', unit]).returncode == 0, UNKNOWN)
    wizard.require(invocation(unit) is None, UNKNOWN)


def control_guard(folder):
    guard = folder / '.service-control'
    guard.mkdir(mode=0o700, exist_ok=True)
    wizard.private_directory(guard)
    return wizard.lock_directory(guard)


def service(action, fields):
    wizard.require(action in ACTIONS or action in READINESS, 'UNKNOWN_OPERATION')
    prepare = action in READINESS
    folder, config = target(fields, prepare=prepare)
    prefix = 'kodex-installation-readiness-' if prepare else 'kodex-installation-backup-'
    unit = prefix + wizard.checksum(str(folder).encode())[:24] + '.service'
    if action.endswith('-status'):
        token = invocation(unit)
        if not token:
            return 'Исполнитель выключен.'

        def verify():
            with control_guard(folder), wizard.sealed_connection(config) as (pinned, connection):
                state = rollout.State(pinned['context'], pinned['kubeconfig'])
                binding = rollout.postgres_binding(state)
                identity = availability.target(state, connection, folder, binding) if prepare else worker.offer(pinned)
                check_target(state, binding, identity, prepare, False)
                wizard.require(invocation(unit) == token, UNKNOWN)
                return identity

        return status(folder, token, release(), verify)
    with control_guard(folder):
        token = invocation(unit)
        if action.endswith('-stop'):
            if token:
                with legacy_guard(folder, prepare):
                    stop(unit, token)
            return 'Приём заявок остановлен. Журнал и архивы сохранены.'
        source = release()
        with wizard.sealed_connection(config) as (pinned, connection):
            state = rollout.State(pinned['context'], pinned['kubeconfig'])
            binding = rollout.postgres_binding(state)
            if prepare:
                identity = availability.target(state, connection, folder, binding)
                options = ['--availability']
            else:
                identity = worker.offer(pinned)
                options = ['--node', backup_node()]
            if token:
                with legacy_guard(folder, prepare):
                    check_target(state, binding, identity, prepare, True)
                    path = folder / 'status.json'
                    wizard.require(path.exists(), UNKNOWN)
                    record = wizard.read_json(path)
                    wizard.require(type(record) is dict and (record.get('invocation') == token or
                                   set(record) == {'ready', 'updated'} and type(record['ready']) is bool
                                   and type(record['updated']) is int), UNKNOWN)
                    if record.get('invocation') == token:
                        wizard.require(record.get('target') == identity, 'BACKUP_TARGET_CHANGED')
                        if record.get('source') == source and record.get('schema') == upgrade.CURRENT_IMAGE_SCHEMA:
                            return status(folder, token, source, lambda: identity)
                    else:
                        verify_legacy_target(unit, identity)
                    stop(unit, token)
            else:
                check_target(state, binding, identity, prepare, False)
        # Прежний ответ не подтверждает новый запуск даже при потере ответа systemd.
        wizard.write_json(folder / 'status.json', dict(
            ready=False, source=source, schema=upgrade.CURRENT_IMAGE_SCHEMA,
            invocation='pending', target=identity, updated=int(time.time()),
        ), replace=True)
        return start(unit, options, config, source, identity)


def legacy_guard(folder, prepare):
    """Прежний исполнитель уже блокирует каталог пробы и изменения готовности."""
    with ExitStack() as locks:
        if not prepare:
            locks.enter_context(worker.worker_guard(folder / 'handoff'))
        locks.enter_context(wizard.lock_directory(folder))
        return locks.pop_all()


def start(unit, options, config, source, identity):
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
            str(Path(__file__).resolve()),
            *options,
            '--source-sha',
            source,
            '--kubeconfig',
            config['kubeconfig'],
            '--state-directory',
            config['state'],
            '--target',
            identity,
        ]
    )
    wizard.require(result.returncode == 0, UNKNOWN)
    return 'Запуск запрошен. Проверьте подключение после первого обращения к базе.'


def serve(args):
    os.umask(0o077)
    rollout.source_identity(args.source_sha)
    config = dict(state=args.state_directory, context='k3d-kodex', kubeconfig=args.kubeconfig)
    folder = wizard.path_of(config['state'])
    wizard.private_directory(folder)
    with wizard.sealed_connection(config) as (pinned, connection):
        state = rollout.State(pinned['context'], pinned['kubeconfig'])
        binding = rollout.postgres_binding(state)
        if args.availability:
            wizard.require(availability.target(state, connection, folder, binding) == args.target, availability.INVALID)
        else:
            wizard.require(worker.offer(pinned) == args.target, worker.INVALID)
            pinned['backup_node'] = backup_node(args.node)
        token = os.environ.get('INVOCATION_ID', '')
        wizard.require(INVOCATION.fullmatch(token) and token != '0' * 32, UNKNOWN)
        while True:
            try:
                with ExitStack() as locks:
                    try:
                        locks.enter_context(control_guard(folder))
                    except wizard.Rejected as error:
                        if str(error) != 'WORK_DIRECTORY_IN_USE':
                            raise
                        # Проверка из мастера не меняет готовность исполнителя.
                        time.sleep(1)
                        continue
                    rollout.source_identity(args.source_sha)
                    current = rollout.postgres_binding(state)
                    wizard.require(
                        current['backend'] == binding['backend']
                        and current['statefulSetUID'] == binding['statefulSetUID'],
                        worker.INVALID,
                    )
                    if args.availability:
                        availability.cycle(state, connection, folder, args.target, current)
                    else:
                        wizard.require(os.access(pinned['backup_node'], os.X_OK), 'BACKUP_NODE_REQUIRED')
                        queue.cycle(state, pinned, args.target, current)
                ready = True
            except (
                OSError,
                ValueError,
                TypeError,
                KeyError,
                subprocess.SubprocessError,
                wizard.Rejected,
                rollout.Rejected,
            ):
                ready = False
            wizard.write_json(folder / 'status.json', dict(
                ready=ready, updated=int(time.time()), invocation=token, target=args.target,
                source=args.source_sha, schema=upgrade.CURRENT_IMAGE_SCHEMA,
            ), replace=True)
            time.sleep(15 if ready else 30)


if __name__ == '__main__':
    parser = argparse.ArgumentParser()
    task = parser.add_mutually_exclusive_group(required=True)
    task.add_argument('--node')
    task.add_argument('--availability', action='store_true')
    for flag in ('--kubeconfig', '--state-directory', '--target', '--source-sha'):
        parser.add_argument(flag, required=True)
    try:
        serve(parser.parse_args())
    except Exception:
        sys.exit('Maintenance service failed to start')
