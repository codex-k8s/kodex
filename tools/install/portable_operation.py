"""Общий просмотр плана и безопасные квитанции локальных операций мастера."""

from dataclasses import dataclass, field
import json
import os
import re
import signal
import subprocess
import threading
import time
import uuid

import portable_wizard as wizard
from portable_kubernetes import Panel

UNKNOWN = ("Результат не подтверждён. Сначала сверьте журнал и состояние цели. "
           "Повтор этой попытки заблокирован до подтверждения результата.")
INVALID = "OPERATION_INPUT_CHANGED"


class UnsupportedInspection(wizard.Rejected):
    """Закреплённая ревизия не смогла сопоставить снимок с исходным путём плана."""


class Pending(str):
    """Исполнитель принял команду, но не подтвердил её завершение."""


@dataclass(frozen=True)
class Review:
    action: str
    details: str
    binding: tuple = field(repr=False)


def require_static_connection(pinned):
    """Проверяем единственную пару кластер/пользователь до первого сетевого запроса."""
    try:
        name = pinned["context"]
        view = json.loads(wizard.read_file(wizard.path_of(pinned["kubeconfig"]), 8 << 20, private=True),
                          object_pairs_hook=wizard.unique_fields)
        entry, = view["contexts"]
        cluster, = view["clusters"]
        identity, = view["users"]
        remote, user = cluster["cluster"], identity["user"]
        allowed = {"token", "client-certificate-data", "client-key-data"}
        wizard.require(view["current-context"] == entry["name"] == name and cluster["name"] and identity["name"] and
                       entry["context"]["cluster"] == cluster["name"] and entry["context"]["user"] == identity["name"] and
                       "proxy-url" not in remote and "certificate-authority" not in remote and
                       user.keys() <= allowed and all(isinstance(v, str) and v for v in user.values()) and
                       ("token" in user or {"client-key-data", "client-certificate-data"} <= user.keys()), INVALID)
    except (AttributeError, KeyError, TypeError, ValueError):
        raise wizard.Rejected(INVALID) from None


def connection_environment(kubeconfig=None, connection_binding=None):
    """Формирует окружение исполнителя без внешних ключей и пользовательских настроек kubectl."""
    env = {key: os.environ[key] for key in ("HOME", "PATH", "LANG") if key in os.environ}
    env.update(KUBECTL_KUBERC="false", KUBERC="off", PYTHONDONTWRITEBYTECODE="1")
    if kubeconfig:
        env["KUBECONFIG"] = kubeconfig
    if connection_binding is not None:
        expected = connection_binding["resolvedKubeconfigSHA256"]
        wizard.require(kubeconfig and wizard.HEX.fullmatch(expected), INVALID)
        env["KODEX_PORTABLE_CONNECTION_SHA256"] = expected
    return env


def invoke(argv, timeout, *, cwd=wizard.ROOT, keep=4096, payload=None, kubeconfig=None, accept_status=None, tls=None,
           owner_approval=False, user_bus=False, connection_binding=None):
    """Фиксированный вызов из доверенного обработчика. В окно не передаются вывод и ошибки процесса."""
    env = connection_environment(kubeconfig, connection_binding)
    if owner_approval:
        wizard.require(os.environ.get("KODEX_OWNER_APPROVED") == "true", INVALID)
        env["KODEX_OWNER_APPROVED"] = os.environ["KODEX_OWNER_APPROVED"]
    if user_bus:
        env.update({key: os.environ[key] for key in ("XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS") if key in os.environ})
    if tls:
        wizard.require(tls.keys() <= wizard.TLS_IPS.keys(), INVALID)
        for key, value in tls.items():
            env[wizard.TLS_IPS[key][1]] = value
    with subprocess.Popen(argv, cwd=cwd, stdin=subprocess.PIPE if payload else subprocess.DEVNULL,
                          stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, env=env, start_new_session=True,
                          umask=0o077) as child:
        expired = threading.Event()

        def expire():
            expired.set()
            try:
                os.killpg(child.pid, signal.SIGKILL)
            except ProcessLookupError:
                pass

        timer = threading.Timer(timeout, expire)
        timer.start()
        try:
            if payload:
                child.stdin.write(payload)
                child.stdin.close()
            tail = bytearray()
            while chunk := child.stdout.read(65536):
                tail.extend(chunk)
                if len(tail) > keep:
                    del tail[:len(tail)-keep]
            code = child.wait()
            wizard.require(not expired.is_set(), "OPERATION_UNCONFIRMED")
            if connection_binding is not None and code == 1 and tail.strip() == b"PORTABLE_INSPECTOR_KUBECONFIG_BINDING_UNSUPPORTED":
                raise UnsupportedInspection()
            if code:
                wizard.require(accept_status and code in accept_status and
                               json.loads(tail, object_pairs_hook=wizard.unique_fields)["status"] in accept_status[code],
                               "OPERATION_UNCONFIRMED")
            return bytes(tail)
        finally:
            timer.cancel()
            timer.join()


def workspace(path):
    folder = wizard.path_of(path)
    wizard.private_directory(folder)
    wizard.require(folder.resolve() == folder, INVALID)
    return folder


def digest(value):
    return wizard.checksum(json.dumps(value, sort_keys=True, separators=(",", ":"), allow_nan=False).encode())


@dataclass(frozen=True)
class Scope:
    """Стабильный адрес операции, без случайного имени результата или меняющегося журнала."""

    name: str
    target: str
    plan: str
    legacy: str = ""

    def __post_init__(self):
        wizard.require(re.fullmatch(r"[a-z0-9-]{1,70}", self.name) and self.target and self.plan, INVALID)

    def __str__(self):
        return self.name + "-" + digest([self.name, self.target, self.plan])


UNRESOLVED = ("STARTED", "PENDING")
RESOLUTIONS = ("VERIFIED", "NOT_APPLIED", "RESUMABLE")


def prior(folder, group):
    path = folder / f"{group}-last.json"
    if not os.path.lexists(path):
        return None
    data = wizard.read_json(path)
    keys = {"attempt", "action", "state", "time"}
    if isinstance(group, Scope):
        keys.update(("scope", "evidence"))
        wizard.require(data.get("scope") == str(group) and (data.get("evidence") == "" or
                       wizard.HEX.fullmatch(data["evidence"])), INVALID)
    wizard.require(set(data) == keys and re.fullmatch("[a-f0-9]{32}", data["attempt"]) and
                   re.fullmatch("[a-z0-9-]{1,60}", data["action"]) and type(data["time"]) is int and
                   data["state"] in ("STARTED", "VERIFIED"), INVALID)
    stem = f"{group}-{data['attempt']}"
    wizard.require(data == wizard.read_json(folder / (stem + ".json")), INVALID)
    result = folder / (stem + ".done.json")
    if os.path.lexists(result):
        completed = wizard.read_json(result)
        wizard.require(completed in (dict(data, state="VERIFIED"), dict(data, state="PENDING")), INVALID)
        data = completed
    else:
        wizard.require(data["state"] == "STARTED", INVALID)
    proof = folder / (stem + ".resolution.json")
    if os.path.lexists(proof):
        final = wizard.read_json(proof)
        wizard.require(isinstance(group, Scope) and data["state"] in UNRESOLVED and
                       final["state"] in RESOLUTIONS and type(final["checked"]) is int and
                       wizard.HEX.fullmatch(final["proof"]) and
                       final == dict(data, state=final["state"], checked=final["checked"], proof=final["proof"]), INVALID)
        return final
    return data


def unresolved_legacy(folder, group):
    if isinstance(group, Scope):
        previous = prior(folder, group.legacy or group.name)
        if previous and previous["state"] in UNRESOLVED:
            return previous
    return None


def receipt(folder, group, actions):
    record = unresolved_legacy(folder, group) or prior(folder, group)
    if record is None:
        return "В этом каталоге ещё нет попыток."
    stamp = time.strftime("%Y-%m-%d %H:%M", time.localtime(record["time"]))
    status = {"STARTED": UNKNOWN, "PENDING": "Исполнитель принял запрос. Дождитесь завершения и отдельно сверьте состояние цели.",
              "VERIFIED": "Исполнитель подтвердил завершение.",
              "NOT_APPLIED": "Сверка подтвердила отсутствие действия. Для новой попытки заново проверьте план.",
              "RESUMABLE": "Исполнитель проверил журнал. Продолжение требует отдельного подтверждения."}[record["state"]]
    return f"{stamp} · {actions[record['action']]} · {record['attempt']}\n{status}"


def witness(path):
    return digest(str(path)) if path else ""


def reconcile(folder, group, action, state, proof, *, evidence=None):
    """Вызывается под общей блокировкой сразу после проверенного чтения исполнителя, без повторного эффекта."""
    wizard.require(isinstance(group, Scope) and state in RESOLUTIONS and proof, INVALID)
    previous = prior(folder, group)
    if not previous or previous["state"] not in UNRESOLVED:
        return False
    if previous["action"] != action or previous["evidence"] != witness(evidence):
        return False
    final = dict(previous, state=state, checked=int(time.time()), proof=digest(proof))
    wizard.write_json(folder / f"{group}-{previous['attempt']}.resolution.json", final)
    wizard.sync_directory(folder)
    return True


def perform(folder, group, review, approved, operation, *, evidence=None, validate=None, single_use_plan=False):
    """До первого эффекта фиксирует намерение. Новый запуск не повторяет прерванное изменение."""
    wizard.require(review == approved, INVALID)
    with wizard.lock_directory(folder):
        previous = unresolved_legacy(folder, group) or prior(folder, group)
        wizard.require(not previous or previous["state"] in RESOLUTIONS, "OPERATION_READBACK_REQUIRED")
        if previous and previous["state"] == "VERIFIED":
            if "proof" in previous:
                return "Сверка уже подтвердила эту попытку. Повторный запуск не выполнялся."
            if single_use_plan:
                return "Этот план уже выполнен. Повторный запуск не выполнялся. Для нового запуска подготовьте новый план."
        if validate:
            validate()
        attempt = uuid.uuid4().hex
        record = dict(action=review.action, attempt=attempt, state="STARTED", time=int(time.time()))
        if isinstance(group, Scope):
            record.update(scope=str(group), evidence=witness(evidence))
        wizard.write_json(folder / f"{group}-{attempt}.json", record)
        wizard.write_json(folder / f"{group}-last.json", record, replace=True)
        wizard.sync_directory(folder)
        result = operation()
        state = "PENDING" if isinstance(result, Pending) else "VERIFIED"
        wizard.write_json(folder / f"{group}-{attempt}.done.json", dict(record, state=state))
        wizard.sync_directory(folder)
        return result


class OperationPanel(Panel):
    """Повторная проверка выбирает тот же специализированный исполнитель после явного подтверждения."""

    def bind(self, actions, execute, info):
        self.approved = None
        self.actions = actions
        self.execute = execute
        self.info = info
        self.action_buttons = self.buttons(actions, self.start)
        for value in self.values.values():
            value.trace_add("write", self.invalidate)
        self.invalidate()

    def invalidate(self, *_):
        self.approved = None
        self.status.set(self.info)
        self.refresh()

    def refresh(self):
        if not self.pending and getattr(self, "timer_handle", None):
            self.window.after_cancel(self.timer_handle)
            self.timer_handle = None
        if hasattr(self, "action_buttons") and "apply" in self.action_buttons:
            self.action_buttons["apply"].state(["!disabled" if self.approved and not self.pending else "disabled"])

    def apply_failure(self, fields):
        return UNKNOWN

    def start(self, action):
        from tkinter import messagebox
        if self.pending:
            return
        fields, approved = self.fields(), self.approved
        if action == "apply" and (approved is None or
            not messagebox.askokcancel(self.actions[action], approved.details, parent=self.window, default="cancel")):
            return
        self.approved = None
        started = time.monotonic()

        def finish(result):
            if isinstance(result, Review):
                self.approved = result
                self.status.set(result.details)
            else:
                self.status.set(result)
            self.refresh()

        def tick():
            if self.pending and self.timer_started == started:
                self.status.set(f"{self.actions[action]} · прошло {int(time.monotonic() - started)} с")
                self.timer_handle = self.window.after(1000, tick)

        def execute():
            try:
                return self.execute(action, fields, approved)
            except UnsupportedInspection:
                return ("Закреплённая версия проверки миграции отклонила защищённый снимок подключения. "
                        "Используйте совместимый проверяющий модуль. План и журнал нужно сохранить. "
                        "Результат операции не подтверждён.")

        self.timer_started = started
        self.run(execute, finish,
                 self.apply_failure(fields) if action == "apply" else self.info + " Проверьте права, параметры и файлы.",
                 self.actions[action] + "…")
        self.timer_handle = self.window.after(1000, tick)
