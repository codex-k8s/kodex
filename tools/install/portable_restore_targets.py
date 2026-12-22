"""Локальная сверка целей пробы. Мастер не запускает восстановление и не выдаёт допуск."""

from dataclasses import dataclass, field
from datetime import datetime, timezone
import json
import os
from pathlib import Path
import re
import stat
import subprocess
import tempfile
import time

import portable_wizard as wizard


ACTIONS = {
    'targets-check': 'Проверить цели',
    'targets-save': 'Сохранить отчёт',
    'targets-readback': 'Сверить отчёт',
}
ENVIRONMENTS = {'production': 'Рабочая', 'staging': 'Стенд'}
HELP = {
    'TARGETS_FILE': 'Выберите обычный файл targets.json с правами 0400 в своём каталоге 0700.',
    'TARGETS_BUILD': 'Нужны Go из поставки и локальный кеш зависимостей backup-controller. Сеть не используется.',
    'TARGETS_REJECTED': 'Контроллер не подтвердил цели. Проверьте набор БД, объектное хранилище, TLS и среду.',
    'TARGETS_IDENTITY': 'Для сверки допуска укажите approval.json и три ожидаемых идентификатора из плана пробы.',
    'TARGETS_APPROVAL': 'Проверьте формат approval.json, его права 0400, три идентификатора и отпечаток целей.',
    'TARGETS_EXPIRY': 'Допуск истёк или действует дольше 24 часов. Запросите актуальные данные у владельца.',
    'TARGETS_CHANGED': 'Входные данные изменились. Проверьте цели заново.',
    'TARGETS_REPORT': 'Проверьте отчёт, текущие файлы пробы и права на каталог 0700. Старые отчёты не заменяются.',
}
LIMIT = 256 << 10
DIGEST = re.compile(r'sha256:[a-f0-9]{64}')
NAME = re.compile(r'[a-z][a-z0-9-]{0,62}')
BACKUP = re.compile(r'[0-9]{8}T[0-9]{6}Z-[a-f0-9]{16}')
TIME = re.compile(r'([0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2})(?:\.([0-9]{1,9}))?(Z|[+-](?:[01][0-9]|2[0-3]):[0-5][0-9])')
NOTICE = 'Пустота и доступность целей не проверялись. Восстановление не запускалось.'


def timestamp(value, code):
    match = TIME.fullmatch(value) if isinstance(value, str) else None
    wizard.require(match, code)
    try:
        # Дробная часть времени Go может содержать до девяти знаков.
        instant = datetime.fromisoformat(match[1] + match[3])
        return int(instant.timestamp()) * 10**9 + int((match[2] or '').ljust(9, '0'))
    except (ValueError, OverflowError, OSError):
        raise wizard.Rejected(code) from None


@dataclass(frozen=True)
class Review:
    environment: str
    digest: str
    pins: tuple[str, str, str] | None
    expires: str | None
    inputs: tuple = field(repr=False)
    checked: str = field(default_factory=lambda: datetime.now(timezone.utc).isoformat(), compare=False)

    def fresh(self):
        if self.expires is not None:
            remaining = timestamp(self.expires, 'TARGETS_EXPIRY') - time.time_ns()
            wizard.require(0 < remaining <= 86400 * 10**9, 'TARGETS_EXPIRY')

    @property
    def summary(self):
        note = (f'Три идентификатора и отпечаток совпали. Срок до {self.expires}.'
                if self.pins else 'Рассчитан отпечаток. Сопоставление с допуском не выполнялось.')
        return f'{ENVIRONMENTS[self.environment]} · {self.checked[:19]} UTC\n{note}\n{NOTICE}'

    def diagnostic(self):
        # Отдельная схема без реквизитов и без полномочий approval.json или квитанции restore-drill.
        result = dict(schema='kodex.restore-target-diagnostic/v1', environment=self.environment,
                      targetSetSha256=self.digest, remoteStateChecked=False, restoreExecuted=False,
                      approvalIssued=False)
        if self.pins:
            result['compared'] = dict(zip(('backupId', 'restoreId', 'approvalId'), self.pins, strict=True),
                                      expiresAt=self.expires)
        return result


def metadata(path, mode):
    """Фиксирует идентичность файла, не читая конфиденциальную конфигурацию целей."""
    wizard.private_directory(path.parent)
    info = path.lstat()
    wizard.require(path.resolve(strict=True) == path and stat.S_ISREG(info.st_mode)
                   and stat.S_IMODE(info.st_mode) == mode and info.st_uid == os.getuid()
                   and info.st_nlink == 1 and 0 < info.st_size <= LIMIT, 'TARGETS_FILE')
    return path, info.st_dev, info.st_ino, info.st_size, info.st_ctime_ns


def protected_path(raw, filename, code):
    try:
        path = wizard.path_of(raw)
        wizard.require(path.name == filename, code)
        return metadata(path, 0o400)
    except (OSError, ValueError, RuntimeError, wizard.Rejected):
        raise wizard.Rejected(code) from None


def build_controller(executable):
    """Собирает фиксированную точку входа из поставки без загрузки модулей и конфигурации оператора."""
    env = {key: os.environ[key] for key in ('HOME', 'PATH', 'GOPATH', 'GOMODCACHE', 'GOCACHE', 'TMPDIR')
           if key in os.environ}
    env.update(GOENV='off', GOWORK='off', GOTOOLCHAIN='local', GOPROXY='off', CGO_ENABLED='0', GOMAXPROCS='2')
    try:
        subprocess.run(['go', 'build', '-mod=readonly', '-buildvcs=false', '-p=2', '-o', str(executable),
                        './cmd/backup-controller'], cwd=wizard.ROOT / 'services/jobs/backup-controller',
                       stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
                       env=env, timeout=180, check=True)
    except (OSError, subprocess.SubprocessError):
        raise wizard.Rejected('TARGETS_BUILD') from None


def fingerprint(environment, path):
    """Единственный читатель targets.json — штатная команда без обращения к БД, кластеру и S3."""
    try:
        with tempfile.TemporaryDirectory(prefix='kodex-check-targets-') as folder:
            executable = Path(folder) / 'backup-controller'
            build_controller(executable)
            result = subprocess.run(
                [str(executable), 'fingerprint-targets'], cwd=folder, stdin=subprocess.DEVNULL,
                env={'DEPLOYMENT_ENVIRONMENT': environment, 'BACKUP_CONTROLLER_RESTORE_TARGETS_FILE': str(path)},
                stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, timeout=15, check=True,
            )
    except (OSError, subprocess.SubprocessError):
        raise wizard.Rejected('TARGETS_REJECTED') from None
    try:
        wizard.require(len(result.stdout) <= 128, 'TARGETS_REJECTED')
        value = json.loads(result.stdout, object_pairs_hook=wizard.unique_fields)
        wizard.require(type(value) is dict and set(value) == {'targetSetSha256'}
                       and isinstance(value['targetSetSha256'], str) and DIGEST.fullmatch(value['targetSetSha256']),
                       'TARGETS_REJECTED')
        return value['targetSetSha256']
    except (ValueError, RecursionError, wizard.Rejected):
        raise wizard.Rejected('TARGETS_REJECTED') from None


def compare_approval(path, pins, digest):
    try:
        data = wizard.read_json(path)
        # Не подставляем идентификаторы из файла в форму. Владелец сверяет их с независимым планом.
        expected = dict(schemaVersion=1, backupId=pins[0], restoreId=pins[1], approvalId=pins[2],
                        targetSetSha256=digest, expiresAt=data.get('expiresAt') if isinstance(data, dict) else None)
        wizard.require(isinstance(data, dict) and type(data.get('schemaVersion')) is int
                       and data == expected and isinstance(data['expiresAt'], str), 'TARGETS_APPROVAL')
        return data['expiresAt']
    except (OSError, ValueError, RecursionError, wizard.Rejected):
        raise wizard.Rejected('TARGETS_APPROVAL') from None


def check(fields):
    environment = fields['targets_environment']
    wizard.require(environment in ENVIRONMENTS, 'TARGETS_REJECTED')
    targets = protected_path(fields['targets_file'], 'targets.json', 'TARGETS_FILE')
    approval = fields.get('targets_approval', '')
    pins = tuple(fields.get(key, '') for key in ('targets_backup_id', 'targets_restore_id', 'targets_approval_id'))
    proof = None
    if approval or any(pins):
        wizard.require(approval and BACKUP.fullmatch(pins[0]) and NAME.fullmatch(pins[1]) and NAME.fullmatch(pins[2]),
                       'TARGETS_IDENTITY')
        proof = protected_path(approval, 'approval.json', 'TARGETS_APPROVAL')
    digest = fingerprint(environment, targets[0])
    expires = compare_approval(proof[0], pins, digest) if proof else None
    inputs = (targets, proof)
    review = Review(environment, digest, pins if proof else None, expires, inputs)
    unchanged(review)
    return review


def unchanged(review):
    review.fresh()
    try:
        for record in review.inputs:
            if record:
                wizard.require(record == metadata(record[0], 0o400), 'TARGETS_CHANGED')
    except (OSError, RuntimeError, wizard.Rejected):
        raise wizard.Rejected('TARGETS_CHANGED') from None


def readback(path, review):
    wizard.require(path.name == 'report.json', 'TARGETS_REPORT')
    before = metadata(path, 0o600)
    data = wizard.read_json(path)
    wizard.require(type(data) is dict and timestamp(data.pop('checkedAt', None), 'TARGETS_REPORT') <= time.time_ns(),
                   'TARGETS_REPORT')
    wizard.require(json.dumps(data, sort_keys=True) == json.dumps(review.diagnostic(), sort_keys=True)
                   and metadata(path, 0o600) == before, 'TARGETS_REPORT')
    unchanged(review)


def save_report(directory, review):
    wizard.private_directory(directory)
    wizard.require(directory.resolve(strict=True) == directory, 'TARGETS_REPORT')
    # Отдельный приватный каталог исключает повторное использование старого пути после прерывания.
    folder = Path(tempfile.mkdtemp(prefix='restore-check-', dir=directory))
    path = folder / 'report.json'
    unchanged(review)
    wizard.write_json(path, dict(review.diagnostic(), checkedAt=review.checked))
    wizard.sync_directory(directory)
    readback(path, review)
    return folder.name + '/report.json'


def execute(action, fields, previous=None):
    wizard.require(action in ACTIONS, 'UNKNOWN_OPERATION')
    if action == 'targets-save':
        wizard.require(previous is not None, 'TARGETS_CHANGED')
        unchanged(previous)
    review = check(fields)
    if action == 'targets-check':
        return review, 'Сверка выполнена локально. Отчёт не даёт разрешения на пробу.'
    try:
        if action == 'targets-readback':
            readback(wizard.path_of(fields['targets_report']), review)
            return review, 'Отчёт совпал с текущей локальной сверкой. Состояние баз и S3 не проверялось.'
        wizard.require(previous == review, 'TARGETS_CHANGED')
        saved = save_report(wizard.path_of(fields['targets_directory']), review)
        return review, 'Сохранён и перечитан локальный отчёт · ' + saved
    except (OSError, ValueError, RuntimeError, wizard.Rejected) as error:
        if isinstance(error, wizard.Rejected) and str(error) in ('TARGETS_CHANGED', 'TARGETS_EXPIRY'):
            raise
        raise wizard.Rejected('TARGETS_REPORT') from None
