"""Локальное завершение подтверждённого TCP-туннеля из Control Center."""

from dataclasses import dataclass
import os
from pathlib import Path
import queue
import re
import selectors
import shutil
import subprocess
import threading
import time

import portable_wizard as wizard
from portable_kubernetes import Panel, identity

ACTIONS = {
    "login": "Создать сессию…",
    "list": "Найти потоки",
    "next": "Следующая страница",
    "profile": "Прочитать профиль",
    "forward": "Открыть порты…",
    "stop": "Остановить",
}
CLI = wizard.ROOT / "tools/dev/managed-kubernetes-port-forward.mjs"
ERROR = "Сверьте сессию, идентификаторы, доступ к потоку и сертификат. Нужен Node.js 24.17 или новее."
INCOMPLETE = ("Порты закрыты. Завершение передачи не подтверждено. "
              "Проверьте соединения в Control Center до нового открытия.")


def command(action, fields, page="", profile=None):
    """Формирует только одну из четырёх команд существующего клиента без shell."""
    wizard.require(action in ("login", "list", "profile", "forward"), "UNSUPPORTED_OPERATION")
    binary = shutil.which("node")
    wizard.require(binary and Path(binary).is_absolute(), "NODE_REQUIRED")
    origin = fields["origin"]
    wizard.require(re.fullmatch(r"https://[A-Za-z0-9.\[\]:-]{1,260}", origin), "INVALID_ORIGIN")
    args = [binary, str(CLI), action, "--origin", origin, "--session-file", str(wizard.path_of(fields["session"]))]
    if fields.get("ca"):
        args += ["--ca-file", str(wizard.path_of(fields["ca"]))]
    if action == "login":
        return args + ["--token-file", str(wizard.path_of(fields["token"]))]
    for key in ("run", "node") if action == "list" else ("run", "node", "invocation", "stream"):
        wizard.require(re.fullmatch(r"[a-z]+_[a-zA-Z0-9_-]{1,96}", fields[key]), "INVALID_REFERENCE")
        args += ["--" + key + "-ref", fields[key]]
    if action == "list" and page:
        args += ["--page-token", page]
    if action == "forward":
        wizard.require(isinstance(profile, Profile) and profile.allowed and
                       profile.context == command("profile", fields), "PROFILE_REQUIRED")
        args += ["--desktop-profile", profile.digest]
        for slot, port in profile.mappings(fields["mapping"]):
            args += ["--map", f"{slot}:{port}"]
    return args


@dataclass(frozen=True)
class Profile:
    context: list
    digest: str
    ports: tuple
    allowed: bool
    summary: str

    def mappings(self, text):
        result = {}
        for item in text.replace(",", " ").split():
            wizard.require(re.fullmatch(r"(?:[0-9]|1[0-5]):(?:0|[1-9][0-9]{0,4})", item), "INVALID_PORT")
            slot, port = map(int, item.split(":"))
            wizard.require(slot not in result and slot < len(self.ports) and port <= 65535
                           and (not port or port not in result.values()), "INVALID_PORT")
            result[slot] = port
        wizard.require(result, "MAPPING_REQUIRED")
        return tuple(result.items())


def request(action, fields, page=""):
    """Результаты уже проверены клиентом. В форму переходят только безопасные координаты."""
    args = command(action, fields, page)
    completed = subprocess.run(args, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
                               stderr=subprocess.DEVNULL, timeout=100, check=True, env={"LC_ALL": "C"})
    raw = completed.stdout.rstrip(b"\n")
    wizard.require(0 < len(raw) <= 1024 * 1024, "INVALID_RESPONSE")
    result = identity.decode_json(raw)
    if action == "login":
        wizard.require(result == {"sessionCreated": True}, "SESSION_NOT_CONFIRMED")
        return "Сессия подтверждена. Укажите запуск и узел."
    if action == "list":
        return ([(item["invocationRef"], item["streamRef"], item["state"]) for item in result["items"]],
                result["nextPageToken"])
    wizard.require(result["streamRef"] == fields["stream"] and result["invocationRef"] == fields["invocation"],
                   "PROFILE_CHANGED")
    profile = result["profile"]
    ports = tuple((item["port"], item["targetPort"]) for item in profile["ports"])
    pairs = ", ".join(f"{i}. {a} → {b}" for i, (a, b) in enumerate(ports))
    resource = result["resource"]
    summary = (f"{result['targetRef']} · {resource['namespace']}/{resource['name']} · до {result['hardDeadline']}\n"
               f"Разрешённые пары по номерам  {pairs}\n"
               f"Активных соединений  {profile['activeConnections']} из {profile['maximumActiveConnections']}")
    allowed = profile["protocol"] == "PORT_FORWARD_SPDY_V1" and not profile["admissionReasonCode"]
    if not allowed:
        summary += "\nОткрытие недоступно. Проверьте допуск и поддержку SPDY в Control Center."
    return Profile(args, wizard.checksum(raw), ports, allowed, summary)


def forward(fields, profile, cancel, events):
    """Останавливает только свой клиент. Получение адресов ещё не означает доставки данных."""
    args = command("forward", fields, profile=profile)
    deadline = time.monotonic() + 100
    addresses = None
    with subprocess.Popen(args, stdin=subprocess.PIPE, stdout=subprocess.PIPE, env={"LC_ALL": "C"},
                          stderr=subprocess.DEVNULL, bufsize=0) as child:
        try:
            with selectors.DefaultSelector() as selector:
                selector.register(child.stdout, selectors.EVENT_READ)
                pending = b""
                while time.monotonic() < deadline:
                    if cancel.is_set() and not child.stdin.closed:
                        child.stdin.close()
                        deadline = time.monotonic() + 40
                    if not selector.select(0.1):
                        continue
                    chunk = os.read(child.stdout.fileno(), 16384)
                    wizard.require(chunk and len(pending) + len(chunk) <= 32768, "INCOMPLETE_RESPONSE")
                    pending += chunk
                    while b"\n" in pending:
                        line, pending = pending.split(b"\n", 1)
                        data = identity.decode_json(line)
                        if addresses is not None:
                            wizard.require(child.wait(timeout=10) == 0 and data["deliveryComplete"] is True and
                                           data["nativeConnectionsJoined"] is True, "DELIVERY_INCOMPLETE")
                            return "Порты закрыты. Передача завершена локально. Результат на целевой стороне проверьте отдельно."
                        addresses = data["listening"]
                        wizard.require(data["streamRef"] == fields["stream"] and data["invocationRef"] == fields["invocation"]
                            and [(item["slot"], item["host"]) for item in addresses] ==
                            [(slot, "127.0.0.1") for slot, _ in profile.mappings(fields["mapping"])]
                            and all(type(item["localPort"]) is int and 0 < item["localPort"] <= 65535 for item in addresses),
                            "LISTENER_MISMATCH")
                        if not child.stdin.closed:
                            deadline = time.monotonic() + 360
                            events.put("Порты открыты на этом компьютере. " + ", ".join(
                                f"Пара {item['slot']} → 127.0.0.1:{item['localPort']}" for item in addresses))
            raise wizard.Rejected("LISTENER_TIMEOUT")
        finally:
            child.stdin.close()
            if child.poll() is None:
                try:
                    child.wait(timeout=10)
                except subprocess.TimeoutExpired:
                    child.kill()
                    child.wait()


class TunnelPanel(Panel):
    def __init__(self, parent):
        super().__init__(parent, "Туннель Kubernetes",
                         "Выберите сессию или создайте её из личного файла входа в папке 0700. "
                         "Укажите идентификаторы запуска и узла из Control Center. Доступ определяет сервер.")
        self.field("origin", "Адрес Control Center (HTTPS)")
        self.field("ca", "Сертификат CA при необходимости", path=True, readonly=True)
        self.field("session", "Существующий файл сессии", path=True, readonly=True)
        self.field("token", "Файл входа для новой сессии", path=True, readonly=True)
        self.buttons({"login": ACTIONS["login"]}, self.choose)
        self.field("run", "Запуск")
        self.field("node", "Узел")
        self.discovery = self.buttons({key: ACTIONS[key] for key in ("list", "next")}, self.choose)
        self.streams = self.field("choice", "Найденные потоки", options=("Выберите поток",))
        self.streams.bind("<<ComboboxSelected>>", self.selected)
        self.field("invocation", "Вызов")
        self.field("stream", "Поток")
        self.field("mapping", "Номер пары и порт, например 0:0", initial="0:0")
        self.actions = self.buttons({key: ACTIONS[key] for key in ("profile", "forward", "stop")}, self.choose)
        self.profile, self.page_token, self.items, self.cancel = None, "", [], None
        self.progress_timer = None
        for key in ("origin", "ca", "session", "run", "node"):
            self.values[key].trace_add("write", self.reset)
        for key in ("invocation", "stream"):
            self.values[key].trace_add("write", self.invalidate)
        self.refresh()

    def invalidate(self, *_):
        self.profile = None
        self.refresh()

    def reset(self, *_):
        self.items, self.page_token = [], ""
        self.streams.configure(values=())
        for key in ("choice", "invocation", "stream"):
            self.values[key].set("")

    def refresh(self):
        if self.pending:
            return
        if self.progress_timer is not None:
            self.window.after_cancel(self.progress_timer)
            self.progress_timer = None
        self.cancel = None
        self.actions["stop"].state(["disabled"])
        self.actions["forward"].state(["!disabled" if self.profile and self.profile.allowed else "disabled"])
        self.discovery["next"].state(["!disabled" if self.page_token else "disabled"])

    def selected(self, *_):
        index = self.streams.current()
        if 0 <= index < len(self.items):
            invocation, stream, _ = self.items[index]
            self.values["invocation"].set(invocation)
            self.values["stream"].set(stream)

    def close(self):
        if self.pending and self.cancel:
            self.choose("stop")
        else:
            super().close()

    def choose(self, action):
        from tkinter import filedialog, messagebox
        if self.pending:
            if action == "stop" and self.cancel:
                self.cancel.set()
                self.actions["stop"].state(["disabled"])
                self.status.set("Останавливаем слушатели и проверяем завершение передачи…")
            return
        fields = self.fields()
        if action == "login":
            output = filedialog.asksaveasfilename(parent=self.window, title="Новый файл сессии в папке 0700")
            if not output or not messagebox.askokcancel("Новая сессия", "Передать данные входа и сохранить сессию?",
                    detail=f"{fields['origin']}\n{output}", default="cancel", parent=self.window):
                return
            # После подтверждения смены сессии даже отказ до сети не должен
            # оставлять активной прежнюю сессию. Старый файл можно выбрать заново.
            self.values["session"].set("")
            fields["session"] = output
        if action == "forward":
            self.start(fields)
            return
        if action not in ("login", "profile", "list", "next"):
            return
        page = self.page_token if action == "next" else ""
        if action in ("list", "next"):
            self.reset()
        self.invalidate()

        def completed(value):
            if action == "login":
                self.values["session"].set(fields["session"])
                self.status.set(value)
            elif action == "profile":
                self.profile = value
                self.status.set(value.summary)
            else:
                self.items, self.page_token = value
                self.streams.configure(values=[f"{a} · {b} · {c}" for a, b, c in self.items])
                self.status.set(f"Потоков на странице  {len(self.items)}. Выберите поток и прочитайте профиль.")
            self.refresh()

        self.run(lambda: request("list" if action == "next" else action, fields, page), completed,
                 ERROR if action != "login" else "Сессия не подтверждена. Сверьте файл сессии до нового входа. " + ERROR,
                 "Запрашиваем сведения у Control Center…")

    def start(self, fields):
        from tkinter import messagebox
        profile = self.profile
        if not profile or not profile.allowed:
            return
        try:
            mapping = profile.mappings(fields["mapping"])
        except wizard.Rejected:
            self.status.set("Укажите номера пар и локальные порты через пробел, например 0:8080 1:0. Ноль выбирает свободный порт.")
            return
        details = "\n".join(f"Пара {slot} → 127.0.0.1:{port or 'авто'}" for slot, port in mapping)
        if not messagebox.askokcancel("Открыть порты", "Локальные приложения смогут подключаться к выбранным портам.",
                detail=profile.summary + "\n" + details, default="cancel", parent=self.window):
            return
        self.invalidate()
        cancel = self.cancel = threading.Event()
        events = queue.Queue()

        def progress():
            if self.pending and self.cancel is cancel:
                if not events.empty() and not cancel.is_set():
                    self.status.set(events.get_nowait())
                self.progress_timer = self.window.after(100, progress)

        self.run(lambda: forward(fields, profile, cancel, events), self.status.set, INCOMPLETE,
                 "Проверяем профиль и открываем локальные порты…")
        self.actions["stop"].state(["!disabled"])
        progress()
