"""Каталог S3, проверка копии и отдельно подтверждаемая очистка объектов стендовой пробы."""

from dataclasses import dataclass, field
import json
import os
from pathlib import Path
import queue
import re
import shutil
import subprocess
import tempfile
import threading
import time

import portable_restore_targets as targets
import portable_wizard as wizard


TARGET_READS = ('preflight-restore', 'inspect-restore-targets', 'inspect-restore-cleanup')
CLEANUP_ACTIONS = {'cleanup-restore-drill': 'Очистить объекты пробы…'}
ACTIONS = {
    'preflight-restore': 'Проверить пустоту целей',
    'inspect-restore-targets': 'Сверить объекты пробы',
    'inspect-restore-cleanup': 'Проверить остаток',
    'list-verified': 'Найти копии',
    'inspect-backup': 'Открыть копию',
    'inspect-candidate': 'Показать манифест',
    'verify-reviewed': 'Записать квитанцию…',
    'inspect-verification': 'Сверить содержимое',
    'inspect-restore-drill': 'Сверить квитанцию пробы',
}
ERRORS = {
    **targets.HELP,
    'VERIFY_UNCERTAIN': 'Запись не подтверждена. Откройте копию по ID и сверьте квитанцию перед новым действием.',
    'CLEANUP_CHANGED': 'Состав пробы или допуск изменился. Снова проверьте остаток перед очисткой.',
    'CLEANUP_UNCERTAIN': 'Очистка не подтверждена. Откройте копию и проверьте остаток. Не повторяйте удаление вслепую.',
    'CATALOG_TARGET': 'В разделе «Цели пробы» выберите файл стенда и сверьте отпечаток с независимым планом.',
    'CATALOG_PROOF': 'Для чтения объектов выберите в «Целях пробы» файл допуска именно к этой пробе.',
    'CATALOG_SOURCE': 'Выберите свой файл repository.json с правами 0400 в личном каталоге 0700.',
    'CATALOG_CONFIG': 'Проверьте среду, префикс и ревизию. После sha256: введите 64 знака от 0 до 9 и от a до f.',
    'CATALOG_TOOLS': 'Для запуска контроллера нужны pg_dump, pg_restore и createdb в PATH.',
    'CATALOG_ID': 'Выберите ID копии из списка или укажите точный ID из плана.',
    'CATALOG_DRILL': 'Нужны ID пробы, ID допуска и отпечаток целей из независимого плана.',
    'CATALOG_CHANGED': 'Источник или копия изменились. Откройте копию заново.',
    'CATALOG_CANCELLED': 'Чтение отменено. Для новой проверки откройте копию заново.',
    'CATALOG_TIMEOUT': 'Время чтения истекло. Проверьте доступность хранилища и повторите проверку.',
    'CATALOG_INVALID': 'Не удалось подтвердить полный ответ для выбранной копии и параметров.',
}
DENIED = {
    'preflight-restore': 'Пустота целей не подтверждена. Проверьте подключения к PostgreSQL и изолированной папке S3 стенда.',
    'inspect-restore-targets': 'Не подтверждены все версии объектов пробы. Проверьте доступ, допуск и квитанцию.',
    'inspect-restore-cleanup': 'Не удалось сверить остаток объектов пробы. Не повторяйте удаление без проверки.',
    'list-verified': 'Список не получен. Проверьте права на чтение версий и полноту каталога. '
                     'При более чем 16 манифестах введите известный ID вручную.',
    'inspect-candidate': 'Манифест не получен. Проверьте ID и доступ к репозиторию.',
    'verify-reviewed': ERRORS['VERIFY_UNCERTAIN'],
    'inspect-backup': 'Копия не подтверждена. Проверьте доступ к репозиторию, ID и наличие квитанции проверки.',
    'inspect-verification': 'Содержимое не подтверждено. Проверьте доступность версий объектов и состояние блокировки.',
    'inspect-restore-drill': 'Квитанция пробы не подтверждена. Проверьте доступ и привязку к плану.',
}
INVALID = 'CATALOG_INVALID'
LOCKS = {'ABSENT': 'нет', 'ACTIVE': 'действует', 'EXPIRED': 'истекла'}


@dataclass(frozen=True)
class Repository:
    environment: str
    prefix: str
    revision: str
    identity: tuple = field(repr=False)

    def check(self):
        wizard.require(self.identity == repository_file(str(self.identity[0])), 'CATALOG_CHANGED')


def repository_file(path):
    # Содержимое читает только штатный контроллер через securefile.Read.
    return targets.protected_path(path, 'repository.json', 'CATALOG_SOURCE')


@dataclass(frozen=True)
class Snapshot:
    source: Repository
    backup_id: str
    digest: str
    metadata: str
    size: int
    databases: int
    objects: int
    finished: str
    release: str
    pin: str
    verified: bool

    def summary(self):
        state = ('Манифест и квитанция проверки совпали.' if self.verified
                 else 'Только манифест. Содержимое и квитанция ещё не проверены.')
        return (f'{state} Копия от {self.finished}.\n'
                f'Базы данных · {self.databases}    Объекты · {self.objects}    Объём · {self.size:,} байт\n'
                f'Манифест · {self.digest}\nSHA-256 версии манифеста · {self.pin}\nВыпуск копии · {self.release}')


@dataclass(frozen=True)
class CleanupPlan:
    backup: Snapshot
    pins: tuple
    review: targets.Review
    remaining: int


@dataclass(frozen=True)
class Result:
    message: str
    snapshot: Snapshot | None = None
    ids: tuple[str, ...] = ()
    catalog: Repository | None = None
    cleanup: CleanupPlan | None = None


def exact(value, *keys):
    wizard.require(type(value) is dict and value.keys() == set(keys), INVALID)


def count(value):
    wizard.require(type(value) is int and 0 <= value < 2**63, INVALID)
    return value


def digest(value):
    wizard.require(isinstance(value, str) and targets.DIGEST.fullmatch(value), INVALID)
    return value


def snapshot(source, backup_id, value, *, verified=True):
    """Из проекции контроллера в окно попадают только проверенные числа, время и SHA-256."""
    exact(value, 'backupId', 'state', 'manifestSha256', 'manifestVersion', 'controllerVersion', 'releaseRevision',
          'startedAt', 'completedAt', 'consistencyStartedAt', 'consistencyFinishedAt', 'databases',
          'objectCount', 'payloadBytes')
    wizard.require(value['backupId'] == backup_id and value['state'] == ('VERIFIED' if verified else 'REVIEW_REQUIRED')
                   and type(value['manifestVersion']) is str and value['manifestVersion']
                   and type(value['controllerVersion']) is str
                   and re.fullmatch('[A-Za-z0-9._-]{1,128}', value['controllerVersion'])
                   and digest(value['releaseRevision']) != 'sha256:' + '0'*64, INVALID)
    dates = [targets.timestamp(value[key], INVALID) for key in
             ('startedAt', 'consistencyStartedAt', 'consistencyFinishedAt', 'completedAt')]
    wizard.require(dates == sorted(dates), INVALID)
    databases = value['databases']
    wizard.require(type(databases) is list and databases, INVALID)
    names = set()
    for db in databases:
        exact(db, 'name', 'schemaVersion', 'schemaSha256')
        wizard.require(type(db['name']) is str and targets.NAME.fullmatch(db['name']) and db['name'] not in names
                       and type(db['schemaVersion']) is str
                       and re.fullmatch('goose:[0-9]+|declared:.+', db['schemaVersion']), INVALID)
        names.add(db['name'])
        digest(db['schemaSha256'])
    # Сравниваем и скрытые поля, в том числе точную версию объекта манифеста.
    binding = wizard.checksum(json.dumps(dict(value, state='VERIFIED'), sort_keys=True).encode())
    pin = 'sha256:' + wizard.checksum((digest(value['manifestSha256']) + '\n' + value['manifestVersion']).encode())
    return Snapshot(source, backup_id, digest(value['manifestSha256']), binding, count(value['payloadBytes']),
                    len(databases), count(value['objectCount']), value['completedAt'], value['releaseRevision'], pin, verified)


def verification(result):
    exact(result, 'backup', 'lock', 'payloadsVerified')
    lock = result['lock']
    wizard.require(result['payloadsVerified'] is True and type(lock) is dict
                   and type(lock.get('state')) is str and lock['state'] in LOCKS, INVALID)
    if lock['state'] == 'ABSENT':
        exact(lock, 'state', 'expiresAt')
        wizard.require(lock['expiresAt'] == '0001-01-01T00:00:00Z', INVALID)
    else:
        exact(lock, 'state', 'expiresAt', 'operation', 'snapshotSha256')
        wizard.require(lock['operation'] in ('backup', 'retention', 'restore', 'verify'), INVALID)
        targets.timestamp(lock['expiresAt'], INVALID)
        digest(lock['snapshotSha256'])
    return f"Содержимое сверено по точным версиям. Блокировка · {LOCKS[lock['state']]}. Новая квитанция не создавалась."


def drill(result, previous, pins):
    exact(result, 'backup', 'restoreId', 'approvalId', 'requestSha256', 'targetSetSha256',
          'completedAt', 'databaseCount', 'objectCount')
    # Порядок полей соответствует manifest.RequestDigest. Все четыре значения ограничены ASCII.
    request = dict(approvalId=pins[1], restoreId=pins[0], backupId=previous.backup_id, targetSetSha256=pins[2])
    expected = 'sha256:' + wizard.checksum(json.dumps(request, separators=(',', ':')).encode())
    wizard.require((result['restoreId'], result['approvalId'], result['targetSetSha256']) == pins
                   and result['requestSha256'] == expected and count(result['databaseCount']) == previous.databases
                   and count(result['objectCount']) == previous.objects, INVALID)
    targets.timestamp(result['completedAt'], INVALID)
    return (f"Квитанция пробы от {result['completedAt']} совпала с планом. "
            "Текущее состояние и очистка целей не проверялись.")


def target_result(action, value, previous):
    if action == 'preflight-restore':
        exact(value, 'state')
        wizard.require(value['state'] == 'EMPTY_TARGETS_READY', INVALID)
        return Result('Целевые базы отсутствуют, папка S3 пуста. Восстановление не запускалось.')
    exact(value, 'operation', 'state', 'remainingObjects')
    remaining = count(value['remainingObjects'])
    wizard.require(value['operation'] == action and remaining <= previous.objects, INVALID)
    if action == 'inspect-restore-targets':
        wizard.require(value['state'] == 'RESTORED_CONTENT_PRESENT' and remaining == previous.objects, INVALID)
        message = f'Совпали все версии объектов S3 · {remaining}. Содержимое баз не проверялось.'
    else:
        wizard.require(value['state'] == ('REMAINING' if remaining else 'EMPTY'), INVALID)
        message = f'Осталось объектов S3 · {remaining}. Удаление не запускалось.'
    return Result(message, previous)


def target_inputs(action, fields, pins):
    # Проверка после очистки допускает историческую квитанцию. Она никогда не разрешает запись.
    wizard.require(fields['environment'] == 'staging' and targets.DIGEST.fullmatch(fields['target']),
                   'CATALOG_TARGET')
    target = targets.protected_path(fields.get('targets_file', ''), 'targets.json', 'TARGETS_FILE')
    proof = None
    if action != 'preflight-restore':
        proof = targets.protected_path(fields.get('targets_approval', ''), 'approval.json', 'CATALOG_PROOF')
        targets.compare_approval(proof[0], (fields['backup_id'], pins[0], pins[1]), fields['target'])
    actual = targets.fingerprint('staging', target[0])
    wizard.require(actual == fields['target'], 'CATALOG_TARGET')
    review = targets.Review('staging', actual, None, None, (target, proof))
    targets.unchanged(review)
    return review


def project(action, raw, source, backup_id, previous, pins):
    wizard.require(0 < len(raw) <= targets.LIMIT, INVALID)
    try:
        value = json.loads(raw, object_pairs_hook=wizard.unique_fields)
    except (ValueError, RecursionError, wizard.Rejected):
        raise wizard.Rejected(INVALID) from None
    if action in TARGET_READS:
        return target_result(action, value, previous)
    if action == 'list-verified':
        exact(value, 'complete', 'backupIds')
        ids = value['backupIds']
        wizard.require(value['complete'] is True and type(ids) is list and len(ids) <= 16
                       and all(isinstance(item, str) and targets.BACKUP.fullmatch(item) for item in ids)
                       and len(ids) == len(set(ids)), INVALID)
        return Result(f'Копий с квитанцией проверки · {len(ids)}.' +
                      (' Выберите ID и откройте копию.' if ids else ''), ids=tuple(sorted(ids, reverse=True)), catalog=source)
    if action == 'inspect-candidate':
        candidate = snapshot(source, backup_id, value, verified=False)
        return Result('Сравните отпечаток с планом. Для проверки копии и записи квитанции нужно подтверждение.', candidate)
    if action == 'inspect-backup':
        return Result('Содержимое и пробное восстановление отдельно не проверялись.', snapshot(source, backup_id, value))
    wizard.require(type(value) is dict and 'backup' in value, INVALID)
    wizard.require(snapshot(source, backup_id, value['backup']) == previous, 'CATALOG_CHANGED')
    message = verification(value) if action == 'inspect-verification' else drill(value, previous, pins)
    return Result(message, previous)


def read(executable, action, env, cancelled):
    """Останавливаем только локального читателя. Он не берёт блокировку и не создаёт квитанций."""
    deadline = time.monotonic() + (21615 if action == 'inspect-verification' else 60)
    with subprocess.Popen([str(executable), action], cwd=executable.parent, stdin=subprocess.DEVNULL,
                          stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, env=env) as process:
        while True:
            if cancelled.is_set() or time.monotonic() >= deadline:
                process.kill()
                process.communicate()
                raise wizard.Rejected('CATALOG_CANCELLED' if cancelled.is_set() else 'CATALOG_TIMEOUT')
            try:
                raw, _ = process.communicate(timeout=0.25)
                wizard.require(process.returncode == 0, 'CATALOG_READ')
                return raw
            except subprocess.TimeoutExpired:
                continue


def cleanup_plan(pins, review, previous, remaining):
    if not remaining:
        return None
    expires = targets.compare_approval(review.inputs[1][0], (previous.backup_id, *pins[:2]), pins[2])
    fresh = targets.Review('staging', pins[2], (previous.backup_id, *pins[:2]), expires, review.inputs)
    try:
        targets.unchanged(fresh)
    except wizard.Rejected as error:
        if str(error) == 'TARGETS_EXPIRY':
            return None
        raise
    return CleanupPlan(previous, pins, fresh, remaining)


def clean_drill(fields, approved):
    """Однократная запись после просмотра. Даже после потери подтверждения команду не повторяем."""
    wizard.require(isinstance(approved, CleanupPlan) and approved.remaining > 0
                   and approved.backup.source.environment == 'staging', 'CLEANUP_CHANGED')
    targets.unchanged(approved.review)
    return execute('inspect-restore-cleanup', fields, approved.backup, threading.Event(),
                   approved.backup.source, approved=approved)


def apply_cleanup(executable, env, plan):
    plan.backup.source.check()
    targets.unchanged(plan.review)
    try:
        # Параметры берутся из повторно проверенного плана, команда закрыта, вывод контроллера не отображаем.
        result = subprocess.run([str(executable), 'cleanup-restore-drill'], cwd=executable.parent,
                                stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
                                env=env, check=True, timeout=90)
        expected = dict(operation='cleanup-restore-drill', state='EMPTY', remainingObjects=0)
        reply = json.loads(result.stdout, object_pairs_hook=wizard.unique_fields)
        wizard.require(reply == expected and type(reply['remainingObjects']) is int, INVALID)
        plan.backup.source.check()
        targets.unchanged(plan.review)
        raw = read(executable, 'inspect-restore-cleanup', env, threading.Event())
        observed = json.loads(raw, object_pairs_hook=wizard.unique_fields)
        target_result('inspect-restore-cleanup', observed, plan.backup)
        wizard.require(observed['state'] == 'EMPTY', INVALID)
        plan.backup.source.check()
        targets.unchanged(plan.review)
    except (OSError, ValueError, RecursionError, subprocess.SubprocessError, wizard.Rejected):
        raise wizard.Rejected('CLEANUP_UNCERTAIN') from None
    return Result('Очистка подтверждена. В S3 не осталось объектов пробы. Базы и копия сохранены.', plan.backup)


def verify_reviewed(executable, env, reviewed, cancelled):
    """Фиксируем просмотренную версию до записи, затем отдельно читаем связанную квитанцию."""
    raw = read(executable, 'inspect-candidate', env, cancelled)
    candidate = project('inspect-candidate', raw, reviewed.source, reviewed.backup_id, None, ()).snapshot
    wizard.require(candidate == reviewed and not cancelled.is_set(), 'CATALOG_CHANGED')
    reviewed.source.check()
    try:
        subprocess.run([str(executable), 'verify-reviewed'], cwd=executable.parent,
                       stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
                       env=dict(env, BACKUP_CONTROLLER_REVIEWED_MANIFEST_SHA256=reviewed.pin),
                       check=True, timeout=21660)
        reviewed.source.check()
        raw = read(executable, 'inspect-backup', env, threading.Event())
        observed = project('inspect-backup', raw, reviewed.source, reviewed.backup_id, None, ()).snapshot
        reviewed.source.check()
        wizard.require(observed.metadata == reviewed.metadata and observed.pin == reviewed.pin, INVALID)
    except (OSError, ValueError, RecursionError, subprocess.SubprocessError, wizard.Rejected):
        raise wizard.Rejected('VERIFY_UNCERTAIN') from None
    return Result('Содержимое проверено. Квитанция подтверждена отдельным чтением из S3.', observed)


def execute(action, fields, previous, cancelled, catalog=None, *, approved=None):
    if action == 'verify-reviewed':
        wizard.require(previous and not previous.verified, 'CATALOG_CHANGED')
        catalog = previous.source
    elif previous and not previous.verified and action not in ('list-verified', 'inspect-backup', 'inspect-candidate', 'preflight-restore'):
        raise wizard.Rejected('CATALOG_CHANGED')
    wizard.require(action in ACTIONS, 'UNKNOWN_OPERATION')
    environment, prefix, revision = (fields[key] for key in ('environment', 'prefix', 'revision'))
    wizard.require(environment in targets.ENVIRONMENTS and len(prefix) <= 256
                   and re.fullmatch(r'[A-Za-z0-9_.-]+(/[A-Za-z0-9_.-]+)*', prefix)
                   and '..' not in prefix and '.' not in prefix.split('/')
                   and targets.DIGEST.fullmatch(revision) and revision != 'sha256:' + '0'*64, 'CATALOG_CONFIG')
    source = Repository(environment, prefix, revision, repository_file(fields['file']))
    wizard.require(not catalog or catalog == source, 'CATALOG_CHANGED')
    env = dict(PATH=os.environ.get('PATH', os.defpath), AWS_EC2_METADATA_DISABLED='true',
               DEPLOYMENT_ENVIRONMENT=environment, BACKUP_CONTROLLER_REPOSITORY_PREFIX=prefix,
               BACKUP_CONTROLLER_RELEASE_REVISION=revision, BACKUP_CONTROLLER_REPOSITORY_CREDENTIALS_FILE=str(source.identity[0]))
    backup_id = fields['backup_id']
    pins = ()
    if action not in ('list-verified', 'preflight-restore'):
        wizard.require(targets.BACKUP.fullmatch(backup_id), 'CATALOG_ID')
        env['BACKUP_CONTROLLER_BACKUP_ID'] = backup_id
    drill_read = action in ('inspect-restore-drill', 'inspect-restore-targets', 'inspect-restore-cleanup')
    if action == 'inspect-verification' or drill_read:
        wizard.require(previous and previous.source == source and previous.backup_id == backup_id, 'CATALOG_CHANGED')
    if drill_read:
        pins = fields['restore_id'], fields['approval_id'], fields['target']
        wizard.require(targets.NAME.fullmatch(pins[0]) and targets.NAME.fullmatch(pins[1])
                       and targets.DIGEST.fullmatch(pins[2]), 'CATALOG_DRILL')
        env.update(BACKUP_CONTROLLER_RESTORE_ID=pins[0], BACKUP_CONTROLLER_EXPECTED_APPROVAL_ID=pins[1],
                   BACKUP_CONTROLLER_EXPECTED_TARGET_SHA256=pins[2])
    review = target_inputs(action, fields, pins) if action in TARGET_READS else None
    wizard.require(all(shutil.which(name) for name in ('pg_dump', 'pg_restore', 'createdb')), 'CATALOG_TOOLS')
    with tempfile.TemporaryDirectory(prefix='kodex-catalog-') as folder:
        executable = Path(folder) / 'backup-controller'
        targets.build_controller(executable)
        source.check()
        wizard.require(not cancelled.is_set(), 'CATALOG_CANCELLED')
        env.update(HOME=folder, BACKUP_CONTROLLER_WORK_DIRECTORY=folder)
        if review:
            if drill_read:
                # Только после сверки точной версии манифеста обращаемся к хранилищу пробы.
                proof = read(executable, 'inspect-restore-drill', env, cancelled)
                project('inspect-restore-drill', proof, source, backup_id, previous, pins)
                source.check()
                env['BACKUP_CONTROLLER_RESTORE_APPROVAL_FILE'] = str(review.inputs[1][0])
            env['BACKUP_CONTROLLER_RESTORE_TARGETS_FILE'] = str(review.inputs[0][0])
            targets.unchanged(review)
            wizard.require(not cancelled.is_set(), 'CATALOG_CANCELLED')
        if action == 'verify-reviewed':
            wizard.require(backup_id == previous.backup_id, 'CATALOG_CHANGED')
            return verify_reviewed(executable, env, previous, cancelled)
        raw = read(executable, action, env, cancelled)
        if review:
            targets.unchanged(review)
        wizard.require(not cancelled.is_set(), 'CATALOG_CANCELLED')
        source.check()
        result = project(action, raw, source, backup_id, previous, pins)
        if action == 'inspect-restore-cleanup':
            count_left = json.loads(raw)['remainingObjects']
            plan = cleanup_plan(pins, review, previous, count_left)
            if approved is not None:
                wizard.require(plan and plan.pins == approved.pins and plan.remaining == approved.remaining
                               and plan.review.inputs == approved.review.inputs and plan.review.expires == approved.review.expires
                               and plan.backup == approved.backup, 'CLEANUP_CHANGED')
                return apply_cleanup(executable, env, plan)
            hint = (' Доступна отдельная очистка.' if plan else
                    ' Для очистки нужен действующий допуск.' if count_left else '')
            return Result(result.message + hint, previous, cleanup=plan)
        return result


def open_catalog(root, main, environment, fields):
    """Отдельная страница в том же окне. При возврате можно перенести только ID открытой копии."""
    import tkinter as tk
    from tkinter import filedialog, messagebox, ttk

    page = ttk.Frame(root, padding=16)
    page.columnconfigure(1, weight=1)
    page.rowconfigure(9, weight=1)
    main.pack_forget()
    page.pack(fill='both', expand=True)
    old_close = root.protocol('WM_DELETE_WINDOW')
    variables = {}
    controls = []
    buttons = {}
    previous = None
    catalog = None
    running = False
    cleanup = None
    writing = False
    cancelled = threading.Event()
    results = queue.Queue()
    status = tk.StringVar(value='Выберите файл доступа к S3 и укажите ревизию выпуска контроллера.')

    def entry(row, name, label, initial=''):
        ttk.Label(page, text=label).grid(row=row, column=0, sticky='w', pady=3)
        variables[name] = tk.StringVar(value=initial)
        widget = ttk.Combobox if name == 'backup_id' else ttk.Entry
        item = widget(page, textvariable=variables[name], width=52)
        item.grid(row=row, column=1, columnspan=1 if name == 'file' else 2, padx=6, sticky='ew')
        controls.append(item)
        return item

    def choose():
        filename = filedialog.askopenfilename(parent=root, title='Файл репозитория · repository.json')
        if filename:
            variables['file'].set(filename)

    scope = 'Проверка копии и сверка пробы' if environment == 'staging' else 'Проверка копии'
    ttk.Label(page, text=f'Копии в S3 · {targets.ENVIRONMENTS[environment]} · {scope}',
              font='TkHeadingFont').grid(row=0, column=0, columnspan=3, sticky='w')
    entry(1, 'file', 'repository.json · 0400')
    browse = ttk.Button(page, text='Обзор…', command=choose)
    browse.grid(row=1, column=2)
    controls.append(browse)
    entry(2, 'prefix', 'Префикс', 'kodex')
    entry(3, 'revision', 'Ревизия · sha256:…')
    selector = entry(4, 'backup_id', 'ID копии', fields['targets_backup_id'].get())
    entry(5, 'restore_id', 'ID пробы', fields['targets_restore_id'].get())
    entry(6, 'approval_id', 'ID допуска', fields['targets_approval_id'].get())
    entry(7, 'target', 'Отпечаток из плана')
    actions = ttk.Frame(page)
    actions.grid(row=8, column=0, columnspan=3, sticky='ew', pady=6)
    actions_shown = [key for key in ACTIONS if key not in TARGET_READS]
    if environment == 'staging':
        actions_shown.extend(TARGET_READS)
        actions_shown.extend(CLEANUP_ACTIONS)
    for index, action in enumerate(actions_shown):
        label = (ACTIONS | CLEANUP_ACTIONS)[action]
        button = ttk.Button(actions, text=label, command=lambda key=action: run(key))
        buttons[action] = button
        button.grid(row=index // 4, column=index % 4, padx=3, pady=2, sticky='ew')
        actions.columnconfigure(index % 4, weight=1)
    info = tk.StringVar()
    ttk.Label(page, textvariable=info, wraplength=670, justify='left').grid(
        row=9, column=0, columnspan=3, sticky='nw')
    progress = ttk.Progressbar(page, mode='indeterminate')
    progress.grid(row=10, column=0, columnspan=3, sticky='ew', pady=4)
    ttk.Label(page, textvariable=status, wraplength=670, justify='left').grid(
        row=11, column=0, columnspan=3, sticky='w')
    footer = ttk.Frame(page)
    footer.grid(row=12, column=0, columnspan=3, sticky='ew', pady=6)

    def toggle():
        for item in controls:
            item.state(['disabled' if running else '!disabled'])
        for action, button in buttons.items():
            disabled = running or (action not in ('list-verified', 'inspect-backup', 'preflight-restore') and not previous)
            if action == 'inspect-candidate':
                disabled = running
            elif action == 'verify-reviewed':
                disabled = running or not previous or previous.verified
            elif previous and not previous.verified and action not in ('list-verified', 'inspect-backup', 'preflight-restore'):
                disabled = True
            if action in CLEANUP_ACTIONS:
                disabled = running or not cleanup
            button.state(['disabled' if disabled else '!disabled'])
        use.state(['disabled' if running or not previous or not previous.verified else '!disabled'])
        back.state(['disabled' if running else '!disabled'])
        cancel.state(['!disabled' if running and not writing else 'disabled'])

    def reset(key):
        nonlocal previous, catalog, cleanup
        cleanup = None
        if key in ('file', 'prefix', 'revision'):
            catalog = None
            selector.configure(values=())
        if key not in ('restore_id', 'approval_id', 'target'):
            previous = None
        info.set(previous.summary() if previous else '')
        status.set('Сравните отпечаток манифеста с планом.' if previous and not previous.verified else
                   'Сверьте квитанцию по плану пробы.' if previous else 'Найдите копии или откройте известный ID.')
        toggle()

    def dismiss(copy=False):
        if running and writing:
            status.set('Дождитесь завершения операции и независимого чтения результата.')
            return
        if running:
            cancelled.set()
            status.set('Отмена чтения. Если идёт сборка контроллера, дождитесь её завершения.')
            return
        if copy:
            if not previous or not previous.verified:
                return
            try:
                previous.source.check()
            except wizard.Rejected:
                reset('file')
                status.set(ERRORS['CATALOG_CHANGED'])
                return
            fields['targets_backup_id'].set(previous.backup_id)
        root.protocol('WM_DELETE_WINDOW', old_close)
        for variable, trace in traces:
            variable.trace_remove('write', trace)
        page.destroy()
        main.pack(fill='both', expand=True)

    def run(action):
        nonlocal previous, running, catalog, cleanup, writing
        if running:
            return
        selected = dict(environment=environment, **{key: variable.get() for key, variable in variables.items()})
        reviewed = previous
        approved = cleanup
        if action in TARGET_READS or action in CLEANUP_ACTIONS:
            selected['targets_file'] = fields['targets_file'].get()
            selected['targets_approval'] = fields['targets_approval'].get()
            if not selected['targets_file'] or not targets.DIGEST.fullmatch(selected['target']):
                status.set(ERRORS['CATALOG_TARGET'])
                return
            if action != 'preflight-restore' and not selected['targets_approval']:
                status.set(ERRORS['CATALOG_PROOF'])
                return
            effect = ('Проверить отсутствие баз PostgreSQL и объектов в S3' if action == 'preflight-restore'
                      else 'Сверить квитанцию и версии объектов в S3')
            if action in CLEANUP_ACTIONS:
                if not approved or not messagebox.askokcancel(
                        CLEANUP_ACTIONS[action],
                        f'Стенд · копия {approved.backup.backup_id}\nПроба {approved.pins[0]} · допуск {approved.pins[1]}\n'
                        f'Отпечаток целей · {approved.pins[2]}\n'
                        f'Удалить версии объектов этой пробы из S3 ({approved.remaining})? Удаление необратимо. '
                        'Базы данных и резервная копия сохранятся.', default='cancel', parent=root):
                    return
            elif not messagebox.askokcancel(ACTIONS[action],
                    f'{effect} на изолированном стенде?\nОтпечаток из плана · {selected["target"]}\n'
                    'Используются файлы из раздела «Цели пробы». Восстановление и удаление не выполняются.',
                    default='cancel', parent=root):
                return
        if action == 'verify-reviewed':
            if not reviewed or reviewed.verified or not messagebox.askokcancel(
                    ACTIONS[action], f'Среда · {environment}\nID копии · {reviewed.backup_id}\n{reviewed.summary()}\n'
                    f'Отпечаток версии · {reviewed.pin}\n'
                    'Контроллер займёт блокировку, перечитает данные и запишет или сверит квитанцию в S3. '
                    'Проверка может занять до шести часов. Не закрывайте мастер.', default='cancel', parent=root):
                return
        if action == 'inspect-verification':
            if not reviewed or not messagebox.askokcancel(
                    ACTIONS[action], f'ID копии · {reviewed.backup_id}\n{reviewed.summary()}\n'
                    'Контроллер перечитает данные из S3. Это может занять до шести часов и увеличить расходы '
                    'на чтение и трафик. Новая квитанция не создаётся.', default='cancel', parent=root):
                return
        previous = None
        running = True
        writing = action in CLEANUP_ACTIONS or action == 'verify-reviewed'
        cleanup = None
        cancelled.clear()
        if action == 'list-verified':
            selector.set('')
            selector.configure(values=())
            catalog = None
        info.set('')
        toggle()
        progress.start()
        started = time.monotonic()

        listing = catalog
        fallback = ERRORS['CLEANUP_UNCERTAIN'] if action in CLEANUP_ACTIONS else DENIED[action]

        def work():
            try:
                value = (clean_drill(selected, approved) if action in CLEANUP_ACTIONS
                         else execute(action, selected, reviewed, cancelled, listing))
            except wizard.Rejected as error:
                value = ERRORS.get(str(error), fallback)
            except Exception:
                # Не выводим пути, stderr или произвольное содержимое ответа.
                value = fallback
            results.put(value)

        def poll():
            nonlocal previous, running, catalog, cleanup, writing
            try:
                value = results.get_nowait()
            except queue.Empty:
                if not cancelled.is_set():
                    task = 'Сверка, очистка и проверка остатка' if action in CLEANUP_ACTIONS else ACTIONS[action]
                    status.set(f'{task} · {int(time.monotonic() - started)} с')
                page.after(150, poll)
                return
            running = False
            writing = False
            progress.stop()
            if cancelled.is_set():
                value = ERRORS['CATALOG_CANCELLED']
            if isinstance(value, Result):
                if action == 'list-verified':
                    catalog = value.catalog
                    selector.configure(values=value.ids)
                previous = value.snapshot
                cleanup = value.cleanup
                info.set(previous.summary() if previous else '')
                status.set(value.message)
            else:
                selector.configure(values=())
                catalog = None
                status.set(value)
            toggle()

        threading.Thread(target=work, daemon=False).start()
        poll()

    cancel = ttk.Button(footer, text='Отменить чтение', command=dismiss)
    back = ttk.Button(footer, text='Назад', command=dismiss)
    use = ttk.Button(footer, text='Перенести ID в цели пробы', command=lambda: dismiss(True))
    back.pack(side='left')
    cancel.pack(side='left', padx=8)
    use.pack(side='right')
    traces = [(var, var.trace_add('write', lambda *_args, name=key: reset(name)))
              for key, var in variables.items()]
    root.protocol('WM_DELETE_WINDOW', page.register(dismiss))
    toggle()
