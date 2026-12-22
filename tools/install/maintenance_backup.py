"""Локальное исполнение подтверждённого плана. Сетевой клиент не выбирает файлы или параметры процессов."""

from dataclasses import dataclass
from pathlib import Path
import re
import shutil

import portable_backup as backup
import portable_wizard as wizard

ACTIONS = ('CREATE', 'CREATE_AND_TEST')
INVALID = 'BACKUP_PLAN_CHANGED'
UNKNOWN = 'BACKUP_RECEIPT_REQUIRED'
# Минимум свободного места соответствует проверке в control-plane-pre-migration-backup.mjs.
RESERVE = 4 * 1024**3


@dataclass(frozen=True)
class Evidence:
    digest: str
    size: int
    restored: bool


def output(fields, operation):
    base = wizard.path_of(fields['state'])
    wizard.require(base.resolve() == base and fields.get('context') == 'k3d-kodex', INVALID)
    wizard.private_directory(base)
    wizard.require(type(operation) is str and re.fullmatch('[a-f0-9]{64}', operation), INVALID)
    return base / ('backup-' + operation)


def offer(fields):
    """Отпечаток меняется при смене подключения, каталога, кластера или источника."""
    return backup.execute('backup-plan', fields, None).digest


def archive(fields):
    directory = Path(fields['state'])
    candidates = list(directory.glob('cp-pre-migration-*'))
    wizard.require(len(candidates) == 1, UNKNOWN)
    wizard.private_directory(candidates[0])
    path = candidates[0] / 'receipt.json'
    wizard.require(path.is_file() and not path.is_symlink(), UNKNOWN)
    reviewed = backup.execute('backup-verify', dict(fields, backup_receipt=str(path)), None)
    return reviewed, (path.parent / 'control-plane.dump').stat().st_size


def worker_guard(directory):
    guard = directory.parent / '.backup-worker'
    guard.mkdir(mode=0o700, exist_ok=True)
    wizard.private_directory(guard)
    return wizard.lock_directory(guard)


def execute(fields, operation, fingerprint, action, authorize, *, observe=False):
    """При неизвестном результате повторно проверяет квитанцию. Создание и проба не повторяются."""
    directory = output(fields, operation)
    wizard.require(action in ACTIONS and wizard.HEX.fullmatch(fingerprint), INVALID)
    intent = dict(operation=operation, fingerprint=fingerprint, action=action)
    with worker_guard(directory):
        wizard.require(offer(fields) == fingerprint, INVALID)
        if observe:
            wizard.private_directory(directory)
        else:
            wizard.require(not directory.exists() and not directory.is_symlink(), UNKNOWN)
            wizard.require(shutil.disk_usage(directory.parent).free >= RESERVE, 'BACKUP_STORAGE_LOW')
            wizard.require(authorize('CREATING'), 'BACKUP_NOT_AUTHORIZED')
            directory.mkdir(mode=0o700)
            wizard.sync_directory(directory.parent)
            wizard.write_json(directory / 'intent.json', intent)
        wizard.require(wizard.read_json(directory / 'intent.json') == intent, INVALID)
        local = dict(fields, state=str(directory))
        if not observe:
            review = backup.execute('backup-plan', local, None)
            wizard.require(offer(fields) == fingerprint, INVALID)
            wizard.require(authorize('CREATING'), 'BACKUP_NOT_AUTHORIZED')
            backup.execute('backup-create', local, review)
        wizard.require(authorize('VERIFYING'), 'BACKUP_NOT_AUTHORIZED')
        checked, size = archive(local)
        wizard.require(offer(fields) == fingerprint, INVALID)
        if action == 'CREATE_AND_TEST':
            evidence = directory / 'restored.json'
            if not observe:
                wizard.require(authorize('TESTING'), 'BACKUP_NOT_AUTHORIZED')
                backup.execute('backup-trial', local, checked)
                wizard.write_json(evidence, dict(**intent, digest=checked.digest))
            wizard.require(
                evidence.is_file() and wizard.read_json(evidence) == dict(**intent, digest=checked.digest), UNKNOWN
            )
        return Evidence(checked.digest, size, action == 'CREATE_AND_TEST')
