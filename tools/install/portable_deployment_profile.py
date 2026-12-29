"""Локальная подготовка профиля до запуска Control Center. Доступ к кластеру не требуется."""

from dataclasses import dataclass
import json
import os
from pathlib import Path
import tempfile
import threading
import queue

import deployment_profile as profile
import portable_wizard as wizard


ACTIONS = {'validate': 'Проверить профиль', 'render': 'Сравнить ресурсы', 'save': 'Сохранить комплект…'}
LIMIT = 16 * 1024 * 1024
DEFAULT = {'version': 1, 'identity': {'mode': 'bundled'}, 'public_tls': {'mode': 'managed'}}


@dataclass(frozen=True)
class Review:
    """Снимок входов и результата, без значений переменных манифеста."""
    inputs: tuple
    digest: str
    summary: str


def index(resources):
    result = {}
    for item in resources:
        meta = item['metadata']
        key = (item['apiVersion'], item['kind'], meta.get('namespace', ''), meta['name'])
        wizard.require(all(isinstance(part, str) and part.isprintable() and len(part) <= 253 for part in key)
                       and key not in result, 'RESOURCE_ID')
        result[key] = item
    return result


def compare(before, after):
    old, new = index(before), index(after)
    changed = []
    for key in sorted(old.keys() | new.keys()):
        if old.get(key) == new.get(key):
            continue
        label = 'добавлен' if key not in old else 'исключён' if key not in new else 'изменён'
        changed.append(f'{label} · {key[1]} · {key[2] or "кластер"}/{key[3]}')
    return f'Ресурсов {len(old)} → {len(new)}. Изменений {len(changed)}.\n' + '\n'.join(changed)


def prepare(fields):
    """Готовит локальные ресурсы, включая kustomize канала, без обращения к кластеру."""
    import yaml
    settings = profile.parse_profile(fields['profile'].encode())
    raw = wizard.read_file(wizard.path_of(fields['input']), LIMIT)
    lock = wizard.read_file(wizard.path_of(fields['release']), 4 * 1024 * 1024)
    resources = [item for item in profile.safe_render_documents(raw) if item is not None]
    wizard.require(bool(resources), 'EMPTY_SOURCE')
    transformed = profile.render_profile(resources, settings, fields['host'], lock)
    rendered = yaml.safe_dump_all(transformed, sort_keys=False).encode()
    wizard.require(len(rendered) <= LIMIT, 'RENDER_TOO_LARGE')
    inputs = (fields['host'], profile.fingerprint(settings), wizard.checksum(raw), wizard.checksum(lock))
    return Review(inputs, wizard.checksum(rendered), compare(resources, transformed)), settings, rendered


def save(fields, review, directory):
    """Пересчитывает показанные изменения и создаёт только новый личный каталог."""
    parent = wizard.path_of(directory)
    wizard.private_directory(parent)
    current, settings, rendered = prepare(fields)
    wizard.require(current == review, 'CHANGED')
    folder = Path(tempfile.mkdtemp(dir=parent, prefix='kodex-profile-'))
    wizard.write_json(folder / 'profile.json', settings)
    path = folder / 'render.yaml'
    with os.fdopen(os.open(path, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600), 'wb') as stream:
        stream.write(rendered)
        stream.flush()
        os.fsync(stream.fileno())
    wizard.sync_directory(folder)
    wizard.sync_directory(parent)
    saved = wizard.read_file(path, LIMIT, private=True)
    wizard.require(wizard.checksum(saved) == current.digest and
                   profile.read_render_profile(list(profile.safe_render_documents(saved))) == settings ==
                   profile.parse_profile(wizard.read_file(folder / 'profile.json', 32768, private=True)), 'READBACK')
    return folder.name


def show(parent):
    """Второе окно принадлежит мастеру. Длительное сравнение не останавливает отрисовку."""
    import tkinter as tk
    from tkinter import filedialog, messagebox, ttk

    window = tk.Toplevel(parent)
    window.title('Kodex · Профиль развёртывания')
    window.transient(parent)
    window.grab_set()
    page = ttk.Frame(window, padding=12)
    page.pack(fill='both', expand=True)
    page.columnconfigure(1, weight=1)
    page.rowconfigure(5, weight=1)
    page.rowconfigure(7, weight=1)
    status = tk.StringVar(value='Выберите профиль или отредактируйте начальный вариант.')
    fields, controls, actions = {}, [], {}
    approved = None
    busy = False

    def toggle():
        editor.configure(state='disabled' if busy else 'normal')
        for widget in controls:
            widget.state(['disabled' if busy else '!disabled'])
        actions['save'].state(['disabled' if busy or not approved else '!disabled'])

    def display(value):
        details.configure(state='normal')
        details.delete('1.0', 'end')
        details.insert('1.0', value)
        details.configure(state='disabled')

    def invalidate(*_):
        nonlocal approved
        approved = None
        display('')
        status.set('Снова проверьте профиль и сравните ресурсы.')
        toggle()

    def load():
        path = filedialog.askopenfilename(parent=window, title='Профиль развёртывания')
        if not path:
            return
        try:
            settings = profile.parse_profile(wizard.read_file(wizard.path_of(path), 32768))
        except (OSError, ValueError, TypeError, RecursionError, wizard.Rejected):
            invalidate()
            status.set('Не удалось открыть профиль. Проверьте путь, формат и поля JSON.')
            return
        editor.delete('1.0', 'end')
        editor.insert('1.0', json.dumps(settings, indent=2, ensure_ascii=False))
        invalidate()

    def choose(key):
        path = filedialog.askopenfilename(parent=window)
        if path:
            fields[key].set(path)

    def perform(action):
        nonlocal approved, busy
        if busy:
            return
        values = {key: value.get().strip() for key, value in fields.items()}
        values['profile'] = editor.get('1.0', 'end-1c')
        previous = approved
        directory = None
        if action == 'save':
            if not previous:
                return
            directory = filedialog.askdirectory(parent=window, mustexist=True)
            if not directory or not messagebox.askokcancel('Сохранить файлы',
                    f'Адрес · {values["host"]}\nSHA-256 · {previous.digest}\nСоздать новый каталог с profile.json и render.yaml? '
                    'Кластер не изменится.', parent=window, default='cancel'):
                return
        busy, approved = True, None
        toggle()
        display('')
        status.set('Проверяем входные данные…')
        result = queue.Queue()

        def run():
            try:
                if action == 'validate':
                    digest = profile.fingerprint(profile.parse_profile(values['profile'].encode()))
                    reply = (None, 'Профиль допустим.', 'SHA-256 профиля · ' + digest)
                elif action == 'render':
                    plan, _, _ = prepare(values)
                    reply = (plan, 'Сверьте список ресурсов до сохранения.', plan.summary + '\nSHA-256 · ' + plan.digest)
                elif action == 'save':
                    name = save(values, previous, directory)
                    reply = (None, 'Сохранение проверено. Кластер не изменялся.', name)
                else:
                    raise wizard.Rejected('UNKNOWN_OPERATION')
            except wizard.Rejected as error:
                message = {'CHANGED': 'Входные файлы изменились. Сравните их заново.',
                           'PRIVATE_WORK_DIRECTORY_REQUIRED': 'Выберите личный каталог с правами 0700.',
                           'READBACK': 'Результат не подтверждён. Не применяйте эти файлы.'}.get(
                               str(error), 'Проверьте пути к файлам, права, размер и уникальность ресурсов.')
                reply = (None, message, '')
            except ImportError:
                reply = (None, 'Для сравнения установите зависимости мастера с PyYAML.', '')
            except Exception as error:
                message = 'Проверьте версию и поля JSON, имя хоста, исходный YAML и ведомость выпуска.'
                if isinstance(error, profile.Rejected) and str(error) == profile.INSTALL_TARGET_PROFILE_REJECTED:
                    message = ('Для новой установки нужны ведомость и ресурсы web-only. '
                               'Каждый ресурс должен быть отдельным документом YAML.')
                reply = (None, message, '')
            result.put(reply)

        def finish():
            nonlocal busy, approved
            try:
                approved, message, summary = result.get_nowait()
            except queue.Empty:
                window.after(100, finish)
                return
            busy = False
            display(summary)
            status.set(message)
            toggle()

        threading.Thread(target=run, daemon=False).start()
        finish()

    ttk.Label(page, text='До установки · исходные файлы из проверенной поставки. Кластер не изменяется.',
              wraplength=640).grid(row=0, column=0, columnspan=3, sticky='w', pady=4)
    for row, (key, title) in enumerate((('input', 'Ресурсы YAML'), ('release', 'Ведомость выпуска JSON'),
                                       ('host', 'Имя хоста без https://')), start=1):
        ttk.Label(page, text=title).grid(row=row, column=0, sticky='w')
        value = fields[key] = tk.StringVar()
        control = ttk.Entry(page, width=48, textvariable=value)
        control.grid(row=row, column=1, sticky='ew', pady=3, padx=6)
        controls.append(control)
        value.trace_add('write', invalidate)
        if key != 'host':
            button = ttk.Button(page, text='Обзор…', command=lambda k=key: choose(k))
            button.grid(row=row, column=2)
            controls.append(button)

    opening = ttk.Button(page, text='Открыть профиль…', command=load)
    opening.grid(row=4, column=0, sticky='w', pady=6)
    controls.append(opening)
    ttk.Label(page, text='Настройки установки JSON · без ключей и паролей').grid(row=4, column=1, sticky='w')
    editor = tk.Text(page, width=78, height=9, wrap='char', undo=True)
    editor.grid(row=5, column=0, columnspan=3, sticky='nsew')
    editor.insert('1.0', json.dumps(DEFAULT, indent=2))
    editor.edit_modified(False)

    def changed(_):
        if editor.edit_modified():
            editor.edit_modified(False)
            invalidate()

    editor.bind('<<Modified>>', changed)
    row = ttk.Frame(page)
    row.grid(row=6, column=0, columnspan=3, sticky='ew')
    for key, label in ACTIONS.items():
        button = ttk.Button(row, text=label, command=lambda k=key: perform(k))
        button.pack(side='left', pady=6, padx=3)
        controls.append(button)
        actions[key] = button
    details = tk.Text(page, width=78, height=6, state='disabled', wrap='char')
    details.grid(row=7, column=0, columnspan=3, sticky='nsew')
    ttk.Label(page, textvariable=status, wraplength=625).grid(row=8, column=0, columnspan=3, sticky='w', pady=6)
    window.protocol('WM_DELETE_WINDOW', lambda: None if busy else window.destroy())
    toggle()
