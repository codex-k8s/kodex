"""Подключение приватного каталога оператора к заявкам владельца из Control Center."""

import argparse
import os
import shutil
from pathlib import Path
import subprocess
import sys
import time

import maintenance_backup as worker
import maintenance_backup_queue as queue
import portable_wizard as wizard
import provider_catalog_rollout as rollout
from provider_catalog_service import command

ACTIONS = {
    'copies-start': 'Подключить к Control Center',
    'copies-status': 'Проверить подключение',
    'copies-stop': 'Отключить',
}


def target(fields):
    """Фиксирует источник и место назначения вне управления браузером."""
    wizard.require(fields['context'] == 'k3d-kodex', 'BACKUP_LOCAL_CONTEXT_REQUIRED')
    base = wizard.path_of(fields['state'])
    wizard.private_directory(base)
    wizard.require(base.resolve() == base, worker.INVALID)
    folder = base / 'control-plane-backups'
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


def service(action, fields):
    wizard.require(action in ACTIONS, 'UNKNOWN_OPERATION')
    folder, config = target(fields)
    unit = 'kodex-installation-backup-' + wizard.checksum(str(folder).encode())[:24] + '.service'
    control = ['systemctl', '--user']
    if action == 'copies-stop':
        result = command([*control, 'stop', unit])
        wizard.require(result.returncode == 0, 'BACKUP_SERVICE_UNKNOWN')
        return 'Приём заявок остановлен. Архивы сохранены.'
    if action == 'copies-status':
        status = command([*control, 'is-active', unit])
        if status.returncode in (3, 4):
            return 'Исполнитель выключен.'
        wizard.require(status.returncode == 0 and status.stdout.strip() == b'active', 'BACKUP_SERVICE_UNKNOWN')
        if (folder / 'status.json').exists():
            record = wizard.read_json(folder / 'status.json')
            if record.get('ready') and 0 <= time.time() - record['updated'] < 120:
                return 'Подключено. Откройте раздел «Администрирование» в Control Center.'
        return 'Служба запущена. Проверьте состояние заявки в Control Center.'
    node = backup_node()
    source = command(['git', '-C', str(wizard.ROOT), 'rev-parse', 'HEAD']).stdout.decode().strip()
    rollout.source_identity(source)
    with wizard.sealed_connection(config) as (pinned, _):
        identity = worker.offer(pinned)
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
            '--node',
            node,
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
    wizard.require(result.returncode == 0, 'BACKUP_SERVICE_UNKNOWN')
    return 'Запуск запрошен. Проверьте подключение после первого обращения к базе.'


def serve(args):
    os.umask(0o077)
    rollout.source_identity(args.source_sha)
    config = dict(state=args.state_directory, context='k3d-kodex', kubeconfig=args.kubeconfig)
    folder = wizard.path_of(config['state'])
    wizard.private_directory(folder)
    with wizard.sealed_connection(config) as (pinned, _):
        state = rollout.State(pinned['context'], pinned['kubeconfig'])
        wizard.require(worker.offer(pinned) == args.target, worker.INVALID)
        pinned['backup_node'] = backup_node(args.node)
        binding = rollout.postgres_binding(state)
        while True:
            try:
                wizard.require(os.access(pinned['backup_node'], os.X_OK), 'BACKUP_NODE_REQUIRED')
                current = rollout.postgres_binding(state)
                wizard.require(
                    current['backend'] == binding['backend']
                    and current['statefulSetUID'] == binding['statefulSetUID'],
                    worker.INVALID,
                )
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
            wizard.write_json(folder / 'status.json', dict(ready=ready, updated=int(time.time())), replace=True)
            time.sleep(15 if ready else 30)


if __name__ == '__main__':
    parser = argparse.ArgumentParser()
    for flag in ('--kubeconfig', '--state-directory', '--target', '--source-sha', '--node'):
        parser.add_argument(flag, required=True)
    try:
        serve(parser.parse_args())
    except Exception:
        sys.exit('Backup service failed to start')
