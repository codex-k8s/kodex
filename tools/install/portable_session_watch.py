"""Наблюдение за исполнителем архива в локальном k3d без выдачи журнала."""

import json
import os
from pathlib import Path
import re
import stat
import tempfile

import portable_wizard as wizard
from portable_kubernetes import Panel
from portable_operation import invoke

ACTIONS = {"watch": "Проверить архив сессии"}
CONTEXT = "k3d-kodex"
NAMESPACE = "kodex-runtime"
CONFIG = Path("/home/s/.kube/config")
WATCHER = wizard.ROOT / "tools/diagnostics/watch-session-archive.mjs"
LIMIT = 256 * 1024
SCOPE = "Нужны контекст k3d-kodex и личный kubeconfig локального стенда с правами 0600."
INPUT = "Проверьте номера сессии, организации, проекта и длительность от 1 до 180 секунд."
ACCESS = ("Результат неизвестен. Проверьте Node.js, kubectl, статический TLS-контекст и права на чтение "
          "тома, заданий, Pod и журнала исполнителя.")
UNKNOWN = "Результат неизвестен. Проверьте доступность наблюдателя, подключение и повторите проверку."
NO_WORKER = "Связь тома подтверждена. За время наблюдения исполнитель не найден. Результат неизвестен."
UNBOUND = "Связь тома с сессией, организацией и проектом не подтверждена. Результат неизвестен."
STAGES = frozenset("""
CONFIGURATION_INVALID RESULT_ENCODE_FAILED RESULT_WRITE_FAILED MODE_INVALID
TASK_MISSING TASK_READ_FAILED TASK_DECODE_FAILED TASK_IDENTITY_INVALID TASK_BINDING_INVALID
TASK_PVC_BINDING_INVALID SNAPSHOT_TASK_INVALID TASK_KIND_UNSUPPORTED SOURCE_PATH_UNSAFE
SOURCE_IDENTITY_INVALID SOURCE_READ_FAILED SOURCE_DIGEST_MISMATCH SOURCE_COMPONENT_UNAVAILABLE
ARCHIVE_ENCODE_FAILED ARCHIVE_BOUND_EXCEEDED OBJECT_PUT_FAILED OBJECT_READBACK_FAILED
OBJECT_READBACK_MISMATCH ARCHIVE_VALIDATION_FAILED OBJECT_STORAGE_UNAVAILABLE
CREDENTIAL_UNAVAILABLE CREDENTIAL_INVALID
""".split())


def connection():
    """Проверяем только метаданные пути, который требует сам наблюдатель."""
    info = CONFIG.lstat()
    wizard.require(CONFIG.resolve() == CONFIG and stat.S_ISREG(info.st_mode) and info.st_nlink == 1
                   and info.st_uid == os.getuid() and stat.S_IMODE(info.st_mode) == 0o600
                   and 0 < info.st_size <= wizard.KUBECONFIG_SIZE_LIMIT, "WATCH_CONFIG_REJECTED")
    return info.st_dev, info.st_ino, info.st_size, info.st_ctime_ns


def report(raw, session):
    """Проверяем порядок событий и принадлежность вывода. Никаких свободных строк в окне."""
    invalid = "WATCH_RESULT_REJECTED"
    wizard.require(0 < len(raw) < LIMIT and raw.endswith(b"\n"), invalid)
    started = bound = finished = unavailable = False
    workers, failures = set(), []
    for line in raw.splitlines():
        wizard.require(0 < len(line) <= 4096, invalid)
        row = json.loads(line, object_pairs_hook=wizard.unique_fields)
        event = row["event"]
        if event == "WATCH_STARTED":
            wizard.require(not started and row["sessionRef"] == session, invalid)
            started = True
        elif event == "WATCH_FINISHED":
            expected = "WORKER_OBSERVED" if workers else "UNKNOWN_NO_WORKER"
            wizard.require(started and not finished and row["observation"] == expected, invalid)
            finished = True
        else:
            wizard.require(started and row["sessionRef"] == session, invalid)
            if event == "PVC_BINDING_VERIFIED":
                wizard.require(not bound and not finished, invalid)
                bound = True
                continue
            worker = (row["podRef"], row["jobRef"])
            wizard.require(bound and all(re.fullmatch(r"[a-z0-9][a-z0-9.-]{0,252}", key) for key in worker), invalid)
            if event == "WORKER_OBSERVED":
                wizard.require(not finished, invalid)
                workers.add(worker)
                continue
            # При остановке follow последняя строка и отказ чтения могут поступить после WATCH_FINISHED.
            wizard.require(worker in workers, invalid)
            if event == "WORKER_LOG_UNAVAILABLE":
                unavailable = True
            else:
                wizard.require(event == "WORKER_LOG_STAGE", invalid)
                stage = row["stage"]
                wizard.require(stage == "UNKNOWN" or stage in STAGES, invalid)
                if stage != "UNKNOWN" and stage not in failures:
                    failures.append(stage)
    wizard.require(finished, invalid)
    if not workers:
        return NO_WORKER if bound else UNBOUND
    message = "Исполнитель найден. "
    if failures:
        message += "Коды ошибок · " + ", ".join(failures) + ". "
    else:
        message += "Знакомых признаков ошибки не обнаружено. "
    if unavailable:
        message += "Чтение журнала прервано или недоступно. "
    return message + "Итог операции проверьте в чате в разделе «Хранение сессии»."


def execute(action, fields):
    failure = INPUT
    try:
        wizard.require(action in ACTIONS, "WATCH_ACTION_REJECTED")
        session, organization, project = (fields[key] for key in ("session", "organization", "project"))
        for prefix, ref in (("ses", session), ("org", organization), ("prj", project)):
            if prefix == "prj" and ref == "":
                continue
            wizard.require(re.fullmatch(prefix + r"_[A-Za-z0-9_-]{4,124}", ref), "WATCH_REFERENCE_REJECTED")
        wizard.require(re.fullmatch("[1-9][0-9]{0,2}", fields["seconds"]) and int(fields["seconds"]) <= 180,
                       "WATCH_DURATION_REJECTED")
        failure = SCOPE
        wizard.require(fields["context"] == CONTEXT and fields["kubeconfig"] == str(CONFIG), "WATCH_SCOPE_REJECTED")
        identity = connection()
        failure = ACCESS
        with tempfile.TemporaryDirectory(prefix="kodex-session-watch-") as directory:
            # Весь временный кеш удаляется и при принудительном завершении группы процессов.
            command = ["/usr/bin/env", "TMPDIR=" + directory, "node", str(WATCHER),
                       "--session-ref", session, "--organization-ref", organization,
                       "--timeout-seconds", fields["seconds"]]
            if project:
                command.extend(("--project-ref", project))
            output = invoke(command, int(fields["seconds"]) + 57, kubeconfig=str(CONFIG), keep=LIMIT)
            failure = UNKNOWN
            wizard.require(connection() == identity, "WATCH_CONFIG_CHANGED")
            return report(output, session)
    except (OSError, ValueError, TypeError, KeyError, wizard.Rejected, RecursionError):
        return failure


class SessionWatchPanel(Panel):
    def __init__(self, parent, context, kubeconfig):
        intro = ("Только чтение в k3d-kodex · kodex-runtime. Укажите идентификаторы из карточки запуска. "
                 "Для сессии без проекта оставьте проект пустым. Не вводите ключи доступа. "
                 "Наблюдение не запускает задачу и не подтверждает сохранность архива.")
        super().__init__(parent, "Проверить архив сессии", intro)
        self.field("context", "Контекст", initial=context, readonly=True)
        self.field("kubeconfig", "Kubeconfig", initial=kubeconfig, readonly=True)
        self.field("organization", "Организация (org_…)")
        self.field("project", "Проект (prj_…)")
        self.field("session", "Сессия (ses_…)")
        self.field("seconds", "Наблюдение, с (1–180)", initial="30")
        self.actions = self.buttons(ACTIONS, self.start)
        for value in self.values.values():
            value.trace_add("write", lambda *_: self.status.set(intro))

    def start(self, action):
        fields = self.fields()
        self.run(lambda: execute(action, fields), self.status.set, UNKNOWN,
                 "Проверяю доступ и ожидаю исполнителя. На подключение и завершение отведено ещё до 57 секунд.")
