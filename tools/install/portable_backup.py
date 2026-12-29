"""Локальная резервная копия перед миграцией через проверенный исполнитель поставки."""

from dataclasses import dataclass
import hashlib
import json
import os
from pathlib import Path
import re
import stat
import subprocess

import portable_rehearsal
import portable_wizard as wizard
import provider_catalog_rollout as rollout

ACTIONS = {
    'backup-plan': 'Проверить источник',
    'backup-create': 'Сохранить копию',
    'backup-verify': 'Сверить копию',
    'backup-trial': 'Пробное восстановление',
}
SCOPE = 'control-plane-custom-dump-and-toc-only'
INVALID = 'BACKUP_RECEIPT_INVALID'


@dataclass(frozen=True)
class Review:
    digest: str
    summary: str
    changes: bool
    receipt_file: Path | None = None


def plan(state, connection, directory):
    target = rollout.target(state)
    workload = rollout.read(state, 'statefulset.apps/kodex-postgresql')
    meta = workload['metadata']
    wizard.require(
        meta['name'] == 'kodex-postgresql'
        and meta['namespace'] == rollout.NAMESPACE
        and not meta.get('deletionTimestamp')
        and rollout.valid_uid(meta['uid'])
        and workload['spec']['replicas'] == 1
        and workload.get('status', {}).get('readyReplicas') == 1,
        'BACKUP_DATABASE_NOT_READY',
    )
    binding = dict(context=state.context, **target, statefulSetUID=meta['uid'])
    digest = wizard.checksum(json.dumps([binding, connection, str(directory)], sort_keys=True).encode())
    summary = (
        f'База control_plane · {state.context} · {rollout.NAMESPACE}\n'
        f'Кластер · {target["clusterUID"]}\nИсточник · {meta["uid"]}\nКаталог · {directory}'
    )
    return binding, Review(digest, summary, True)


def verify(directory, binding, receipt_file, expected=None, *, trial=None):
    """Пересчитывает хеш файла по дескриптору до передачи доверенной копии на пробное восстановление."""
    folder = receipt_file.parent
    wizard.require(
        folder.parent == directory
        and folder.resolve() == folder
        and re.fullmatch(r'cp-pre-migration-[a-zA-Z0-9]{6}', folder.name)
        and receipt_file.name == 'receipt.json',
        INVALID,
    )
    wizard.private_directory(folder)
    receipt = wizard.read_json(receipt_file)
    archive = folder / 'control-plane.dump'
    wizard.require(
        (expected is None or expected == receipt)
        and receipt.get('scope') == SCOPE
        and receipt.get('status') == 'PASS'
        and receipt.get('path') == str(archive)
        and all(receipt.get(k) == v for k, v in binding.items())
        and receipt.get('backend', {}).get('database') == 'control_plane'
        and type(receipt.get('bytes')) is int
        and 5 < receipt['bytes'] <= 2 * 1024**3,
        INVALID,
    )
    fd = os.open(archive, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
    with os.fdopen(fd, 'rb') as stream:
        info = os.fstat(stream.fileno())
        wizard.require(
            stat.S_ISREG(info.st_mode)
            and info.st_uid == os.getuid()
            and stat.S_IMODE(info.st_mode) == 0o600
            and info.st_nlink == 1
            and info.st_size == receipt['bytes'],
            INVALID,
        )
        digest = hashlib.file_digest(stream, 'sha256').hexdigest()
        wizard.require(
            digest == receipt.get('sha256') and os.fstat(stream.fileno()).st_ctime_ns == info.st_ctime_ns, INVALID
        )
        if trial is not None:
            wizard.require(trial == digest, INVALID)
            stream.seek(0)
            version = portable_rehearsal.restore(stream)
            wizard.require(os.fstat(stream.fileno()).st_ctime_ns == info.st_ctime_ns, INVALID)
            return Review(digest, f'Проверена отдельная база · {version}\nSHA-256 · {digest}', False, receipt_file)
    return Review(
        digest, f'Файл · {archive}\nРазмер · {info.st_size:,} байт\nSHA-256 · {digest}', False, receipt_file
    )


def execute(action, fields, review):
    wizard.require(action in ACTIONS, 'UNKNOWN_OPERATION')
    base = wizard.path_of(fields['state'])
    wizard.private_directory(base)
    config = dict(context=fields['context'], kubeconfig=fields['kubeconfig'])
    wizard.require(config['context'] == 'k3d-kodex' and base.resolve() == base, 'BACKUP_LOCAL_CONTEXT_REQUIRED')
    with wizard.lock_directory(base), wizard.sealed_connection(config, static=True) as (pinned, connection):
        state = rollout.State(config['context'], pinned['kubeconfig'])
        binding, proposed = plan(state, connection, base)
        if action == 'backup-plan':
            return proposed
        if action == 'backup-trial':
            wizard.require(review is not None and not review.changes and review.receipt_file is not None, INVALID)
            return verify(base, binding, review.receipt_file, trial=review.digest)
        if action == 'backup-verify':
            return verify(base, binding, wizard.path_of(fields['backup_receipt']))
        wizard.require(proposed == review, 'BACKUP_TARGET_CHANGED')
        args = [
            fields.get('backup_node', 'node'),
            str(wizard.ROOT / 'tools/deploy/control-plane-pre-migration-backup.mjs'),
            '--context',
            state.context,
            '--kubeconfig',
            str(state.kubeconfig),
            '--cluster-uid',
            binding['clusterUID'],
            '--namespace-uid',
            binding['namespaceUID'],
            '--output-directory',
            str(base),
        ]
        try:
            result = subprocess.run(
                args, cwd=wizard.ROOT, timeout=850, stdin=subprocess.DEVNULL, capture_output=True, check=True
            )
        except (FileNotFoundError, PermissionError):
            # До старта процесса нет внешнего эффекта. Ненулевой код или тайм-аут требуют сверки.
            raise wizard.Rejected('BACKUP_NODE_REQUIRED') from None
        except (OSError, subprocess.SubprocessError):
            raise wizard.Rejected('BACKUP_UNCONFIRMED') from None
        receipt = rollout.exact_json(result.stdout)
        wizard.require(plan(state, connection, base)[1] == review, 'BACKUP_TARGET_CHANGED')
        return verify(base, binding, Path(receipt['path']).parent / 'receipt.json', receipt)
