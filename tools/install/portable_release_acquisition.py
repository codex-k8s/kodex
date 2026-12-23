"""Получение подписанных файлов на узле установки без доступа к Kubernetes."""

from contextlib import contextmanager, suppress
from dataclasses import dataclass, field, replace
import json
import os
from pathlib import Path
import signal
import stat
import subprocess
import tempfile

import bootstrap_upgrade as upgrade
import portable_policy as policy
import portable_rehearsal as rehearsal
import portable_wizard as wizard
from verified_installed_release import ASSET_LIMITS, VERIFIER


ACTIONS = {
    'release-review': 'Проверить выпуск',
    'release-save': 'Сохранить комплект',
    'release-readback': 'Сверить сохранённый',
}
HELP = {
    'RELEASE_TAG': 'Укажите точный тег из раздела «Обновления» или из публикации выпуска.',
    'RELEASE_DIRECTORY': 'Выберите собственный каталог 0700 без символических ссылок.',
    'RELEASE_SOURCE': 'Проверьте наличие трёх файлов, владельца и права 0600. Ссылки не допускаются.',
    'RELEASE_CHANGED': 'Выпуск, файлы или каталог изменились. Повторите проверку перед сохранением.',
    'RELEASE_REJECTED': 'Проверка выпуска не пройдена. Сверьте тег, источник, подпись и файл версий.',
    'RELEASE_UNAVAILABLE': 'Проверьте доступ к GitHub, наличие тега и файлов выпуска. Повторите проверку.',
    'RELEASE_TIMEOUT': 'Истекло время проверки выпуска. Каталог назначения не изменялся.',
    'RELEASE_TOOL': 'Проверьте наличие Node.js, Git и инструментов проверки в доверенной поставке.',
    'RELEASE_WRITE': 'Сохранение не подтверждено. Сверьте каталог комплекта. Для неполного комплекта выберите другую папку назначения.',
}
TIMEOUT = 90


def bundle_name(assets):
    """Имя связывает комплект с одобренным манифестом и после перезапуска мастера."""
    return 'kodex-release-' + wizard.checksum(assets['release-manifest.json'])


@dataclass(frozen=True)
class Directory:
    path: Path
    device: int
    inode: int
    changed: int


@dataclass(frozen=True)
class Review:
    tag: str
    revision: str
    profile: str
    lock: str
    control_plane: int
    source: Directory | None
    target: Directory
    assets: dict = field(repr=False)
    saved: bool = False

    @property
    def directory(self):
        if self.saved:
            return self.target.path
        return self.target.path / bundle_name(self.assets)

    @property
    def summary(self):
        return (f'{self.tag} · {self.profile}\nРевизия · {self.revision}\n'
                f'SHA-256 файла версий · {self.lock}')


def schema_steps(source):
    """Показываем лишь однозначные шаги точного каталога. Допуск остаётся за bootstrap_upgrade."""
    target = upgrade.CURRENT_IMAGE_SCHEMA
    steps = []
    while source < target:
        predecessors = upgrade.EXACT_CATALOG_FORWARD.get(target, ())
        if target not in upgrade.EXACT_CATALOG_PROOFS or not predecessors:
            return None
        steps.append(target)
        if source in predecessors:
            return tuple(reversed(steps))
        if len(predecessors) != 1 or predecessors[0] >= target:
            return None
        target = predecessors[0]
    return () if source == target else None


def schema_notice(source):
    """Сравниваем схему подписанного исходного выпуска с кодом мастера до обслуживания."""
    if source > upgrade.CURRENT_IMAGE_SCHEMA:
        return 'Схема выпуска новее схемы мастера. Не выполняйте откат.'
    steps = schema_steps(source)
    if steps is None:
        return 'Однозначный путь к схеме мастера не найден. Не включайте обслуживание.'
    if not steps:
        return 'Схема Control Plane совпадает. Для оценки перехода проверьте прежний выпуск.'
    if len(steps) == 1:
        return 'Для одного шага к схеме мастера нужны проверки рендера, образов и квитанций.'
    return f'Прямой переход запрещён. Не включайте обслуживание. Число промежуточных выпусков — {len(steps) - 1}.'


def schema_details(review):
    """Ограничения схемы не зависят от тега и не подтверждают фактическое состояние установки."""
    source = review.control_plane
    steps = schema_steps(source)
    lines = [f'{review.tag} · Control Plane', f'Исходная схема · {source}',
             f'Схема мастера · {upgrade.CURRENT_IMAGE_SCHEMA}']
    if steps:
        lines += ['', f'Переходов по каталогу · {len(steps)}']
        lines += [' → '.join(map(str, steps[i:i + 2])) for i in range(0, len(steps), 2)]
        lines.append('На каждый шаг нужны подписанный комплект, совместимые образы и квитанция.')
        if len(steps) > 1:
            lines.append('Наличие комплектов не проверялось.')
    if source not in rehearsal.RESTORED:
        lines.append('Пробное восстановление исходной схемы в мастере недоступно.')
    if steps and source == upgrade.ROUTE_REGISTRATION_IMAGE_SCHEMA:
        lines += ['', 'Если действует политика RPC 125, нужны отдельные ротации.']
        lines += [policy.PROFILES[key] for key in (
            'SEARCH_AND_ROUTE_DECISIONS_125_127', 'INSTALLATION_BACKUP_127_128', 'INSTALLATION_AVAILABILITY_128_129',
        )]
    lines += ['', 'Установка и политика RPC не проверялись. Сверьте их отдельно.']
    return '\n'.join(lines)


@contextmanager
def directory_fd(path):
    """Проходим от корня без ссылок и сохраняем дескриптор для всех дочерних операций."""
    flags = os.O_DIRECTORY | os.O_NOFOLLOW | os.O_RDONLY
    descriptor = os.open('/', flags)
    try:
        for part in path.parts[1:]:
            child = os.open(part, flags, dir_fd=descriptor)
            os.close(descriptor)
            descriptor = child
        yield descriptor
    finally:
        os.close(descriptor)


def identity(path, descriptor):
    info = os.fstat(descriptor)
    wizard.require(info.st_uid == os.getuid() and stat.S_IMODE(info.st_mode) == 0o700, 'RELEASE_DIRECTORY')
    return Directory(path, info.st_dev, info.st_ino, info.st_ctime_ns)


def pin(raw):
    try:
        path = wizard.path_of(raw)
        with directory_fd(path) as descriptor:
            return identity(path, descriptor)
    except OSError:
        raise wizard.Rejected('RELEASE_DIRECTORY') from None


def read_assets(folder):
    """Считываем только три ограниченных файла. Замена каталога или файла отменяет проверку."""
    try:
        assets = {}
        with directory_fd(folder.path) as parent:
            wizard.require(identity(folder.path, parent) == folder, 'RELEASE_CHANGED')
            for name, limit in ASSET_LIMITS.items():
                fd = os.open(name, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK, dir_fd=parent)
                with os.fdopen(fd, 'rb') as stream:
                    info = os.fstat(fd)
                    wizard.require(stat.S_ISREG(info.st_mode) and info.st_uid == os.getuid()
                                   and stat.S_IMODE(info.st_mode) == 0o600 and info.st_nlink == 1
                                   and 0 < info.st_size <= limit, 'RELEASE_SOURCE')
                    assets[name] = stream.read(limit + 1)
                    wizard.require(len(assets[name]) == info.st_size and
                                   os.fstat(fd).st_ctime_ns == info.st_ctime_ns, 'RELEASE_CHANGED')
        wizard.require(pin(str(folder.path)) == folder, 'RELEASE_CHANGED')
        return assets
    except OSError:
        raise wizard.Rejected('RELEASE_SOURCE') from None


def write_assets(parent, assets):
    # Подпись появляется последней. Прерванную запись нельзя принять за полный комплект.
    for name in ('release-manifest.json', 'release-lock.json', 'release-manifest.sig'):
        fd = os.open(name, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, 0o600, dir_fd=parent)
        with os.fdopen(fd, 'wb') as stream:
            stream.write(assets[name])
            stream.flush()
            os.fsync(fd)
    os.fsync(parent)


def invoke(directory, tag, local):
    """Ограниченный запуск штатной команды. Ни настройки Git, ни ключи не поступают от формы."""
    command = ['node', str(VERIFIER), 'acquire', '--tag', tag, '--output-parent', str(directory)]
    if local:
        command.extend(['--bundle', str(directory / 'source')])
    env = dict(PATH=os.environ['PATH'], HOME=str(directory), TMPDIR=str(directory), LC_ALL='C')
    try:
        with subprocess.Popen(command, cwd=directory, env=env, stdin=subprocess.DEVNULL,
                              stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                              start_new_session=True, umask=0o077) as process:
            try:
                output, error = process.communicate(timeout=TIMEOUT)
            except subprocess.TimeoutExpired:
                with suppress(ProcessLookupError):
                    os.killpg(process.pid, signal.SIGKILL)
                process.communicate()
                raise wizard.Rejected('RELEASE_TIMEOUT') from None
    except OSError:
        raise wizard.Rejected('RELEASE_TOOL') from None
    if process.returncode:
        unavailable = {b'UPDATE_GIT_READ_FAILED', b'UPDATE_SELECTED_TAG_NOT_FOUND',
                       b'UPDATE_RELEASE_ASSET_MISSING', b'UPDATE_RELEASE_ASSET_UNAVAILABLE'}
        raise wizard.Rejected('RELEASE_UNAVAILABLE' if error.strip() in unavailable else 'RELEASE_REJECTED')
    return json.loads(output, object_pairs_hook=wizard.unique_fields)


def acquire(tag, source, target, saved):
    # Даже для локального комплекта команда сверяет точный тег с Git до и после чтения.
    original = read_assets(source) if source else None
    with tempfile.TemporaryDirectory(prefix='kodex-acquire-') as name:
        work = Path(name)
        if original:
            (work / 'source').mkdir(mode=0o700)
            with directory_fd(work / 'source') as parent:
                write_assets(parent, original)
        result = invoke(work, tag, source is not None)
        output = wizard.path_of(result['directory'])
        wizard.require(result['status'] == 'RELEASE_ACQUIRED' and output.parent == work
                       and output.name.startswith('kodex-release-'), 'RELEASE_REJECTED')
        assets = read_assets(pin(str(output)))
        manifest = json.loads(assets['release-manifest.json'], object_pairs_hook=wizard.unique_fields)
        wizard.require(manifest['tag'] == tag and manifest['releaseLockSHA256'] == wizard.checksum(assets['release-lock.json'])
                       and result == dict(manifest, status='RELEASE_ACQUIRED', directory=str(output)), 'RELEASE_REJECTED')
        control_plane = manifest['schemaHeads']['control-plane']
        wizard.require(type(control_plane) is int and control_plane > 0, 'RELEASE_REJECTED')
    if source:
        wizard.require(original == assets == read_assets(source), 'RELEASE_CHANGED')
    if saved:
        wizard.require(target.path.name == bundle_name(assets), 'RELEASE_CHANGED')
    wizard.require(pin(str(target.path)) == target, 'RELEASE_CHANGED')
    return Review(tag, manifest['sourceSHA'], manifest['profile'], manifest['releaseLockSHA256'], control_plane,
                  source, target, assets, saved)


def publish(review):
    """Создаём только новый каталог под подтверждённым родителем. Повтор допускает лишь те же байты."""
    target, output = review.target, review.directory
    try:
        with directory_fd(target.path) as parent:
            wizard.require(identity(target.path, parent) == target, 'RELEASE_CHANGED')
            try:
                os.mkdir(output.name, 0o700, dir_fd=parent)
            except FileExistsError:
                folder = pin(str(output))
            else:
                child = os.open(output.name, os.O_DIRECTORY | os.O_RDONLY | os.O_NOFOLLOW, dir_fd=parent)
                try:
                    wizard.require(identity(output, child) == pin(str(output)), 'RELEASE_WRITE')
                    write_assets(child, review.assets)
                    folder = identity(output, child)
                finally:
                    os.close(child)
                os.fsync(parent)
            current = pin(str(target.path))
            wizard.require((current.device, current.inode) == (target.device, target.inode), 'RELEASE_WRITE')
            wizard.require(read_assets(folder) == review.assets, 'RELEASE_WRITE')
            return replace(review, target=folder, saved=True)
    except (OSError, wizard.Rejected) as error:
        if isinstance(error, wizard.Rejected) and str(error) == 'RELEASE_CHANGED':
            raise
        raise wizard.Rejected('RELEASE_WRITE') from None


def execute(action, fields, previous=None):
    wizard.require(action in ACTIONS, 'UNKNOWN_OPERATION')
    tag = fields.get('release_tag', '')
    wizard.require(tag and tag.isprintable() and tag == tag.strip() and not tag.startswith('-')
                   and len(tag.encode()) <= 1024, 'RELEASE_TAG')
    saved = action == 'release-readback'
    target = pin(fields.get('release_saved' if saved else 'release_output', ''))
    source = target if saved else pin(fields['release_bundle']) if fields.get('release_bundle') else None
    if action == 'release-save':
        wizard.require(previous and not previous.saved and (previous.tag, previous.source, previous.target)
                       == (tag, source, target), 'RELEASE_CHANGED')
    try:
        reviewed = acquire(tag, source, target, saved)
    except (OSError, KeyError, TypeError, ValueError):
        raise wizard.Rejected('RELEASE_REJECTED') from None
    if action != 'release-save':
        return reviewed
    wizard.require(reviewed == previous, 'RELEASE_CHANGED')
    return publish(reviewed)
