"""Локальная часть подключения Kubernetes. Права и допуски выдаёт Control Center."""

from dataclasses import dataclass
import importlib.util
import json
import os
from pathlib import Path
import queue
import shutil
import threading
from types import SimpleNamespace

import portable_wizard as wizard


def _module(name):
    """Импортирует штатные обработчики CLI только из доверенной поставки."""
    path = wizard.ROOT / "tools/dev" / (name + ".py")
    spec = importlib.util.spec_from_file_location(name, path)
    result = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(result)
    return result


secret = _module("managed-kubernetes-resource-material")
identity = secret.wire
exporter = _module("managed_kubernetes_identity_export")
ACTIONS = {
    "export": "Экспортировать контекст…",
    "inspect": "Получить метаданные",
    "upload": "Передать файл…",
    "observe": "Сверить результат…",
}
IDENTITY = "Kubeconfig"
PATCH = "kubernetes.patch"
UNKNOWN = "Результат не подтверждён. Не повторяйте загрузку. Сверьте состояние в Control Center по ссылке или ключу подготовки."
STATUS = {
    "COMPLETED": "Файл принят. Обновите подключение в Control Center и проверьте доступ.",
    "AVAILABLE": "Материал готов. Изменение Secret требует отдельного допуска.",
    "PREPARED": "Допуск выдан. Доставка не подтверждена.",
    "ATTEMPTING": "Загрузка начата. Сверьте состояние в Control Center.",
    "EXPIRED": "Допуск истёк. Проверьте состояние в Control Center.",
    "CANCELLED": "Допуск отменён.",
    "CONSUMED": "Материал использован. Проверьте изменение Secret отдельно.",
    "ACK_REJECTED": "Подтверждение отклонено. Сверьте состояние в Control Center.",
    "UNKNOWN": UNKNOWN,
}


@dataclass(frozen=True)
class Metadata:
    size: int
    digest: str
    destination: str

    def summary(self):
        return f"{self.destination}\n{self.size} байт · SHA-256 {self.digest}"


@dataclass(frozen=True)
class Approval:
    """Снимок без исходного файла, ключей, паролей и разрешения передачи."""
    action: str
    reference: str
    binding: str
    metadata: Metadata
    details: str


def export_context(fields, output):
    """Ограничивает команду установленным kubectl и создаёт только новый закрытый файл."""
    path = wizard.path_of(output)
    wizard.private_directory(path.parent)
    binary = shutil.which("kubectl")
    wizard.require(binary and fields["canonical"], "KUBECTL_EXPORT_REQUIRED")
    args = SimpleNamespace(kubectl=binary, kubeconfig=wizard.path_of(fields["source"]),
                           context=fields["context"], target_context=fields["canonical"], output=path)
    exporter.export_identity(args, identity.read_private, identity.decode_json)
    return inspect_file({"operation": IDENTITY, "file": output})


def parameters(fields, action):
    operation = fields["operation"]
    wizard.require(operation in (IDENTITY, *secret.OPERATIONS), "UNSUPPORTED_OPERATION")
    args = SimpleNamespace(command=action, operation=operation)
    if action != "inspect":
        args.admission_file = wizard.path_of(fields["admission"])
    if action != "observe":
        path = wizard.path_of(fields["file"])
        args.kubeconfig = path
        args.patch_file = path if operation == PATCH else None
        args.secret_file = None if operation == PATCH else path
        for key in ("namespace", "name", "secret_type", "patch_type"):
            setattr(args, key, fields[key] if operation == PATCH else None)
    return args


def material(args):
    if args.operation == IDENTITY:
        return {}, identity.read_private(args.kubeconfig, identity.MAXIMUM_MATERIAL)
    return secret.private_source(args)


def metadata(destination, content):
    title = IDENTITY
    if destination:
        title = " · ".join(filter(None, (
            destination["operation"], destination["namespace"],
            destination["name"] or "generateName=" + destination["generateName"],
            destination["secretType"], destination["patchType"],
        )))
        wizard.require(title.isprintable(), "INVALID_DESTINATION")
    return Metadata(len(content), wizard.checksum(content), title)


def inspect_file(fields):
    return metadata(*material(parameters(fields, "inspect")))


def snapshot(action, view, permit, endpoint, content):
    """Привязывает решение к получателю, TLS, полному допуску и каноническому телу."""
    reference = view.get("setupRef") or view["materialRef"]
    if action == "upload" and "setupRef" in view:
        # Нельзя по ошибке передать исходный файл с доступом к нескольким кластерам.
        exporter.validate_selected(identity.decode_json(content), view["canonicalContext"], True)
    binding = wizard.checksum(json.dumps([view, endpoint, wizard.checksum(permit)],
                                         sort_keys=True, separators=(",", ":")).encode())
    destination = {} if "setupRef" in view else {key: view[key] for key in
            ("operation", "namespace", "name", "generateName", "secretType", "patchType")}
    info = metadata(destination, content)
    effect = (info.summary() if action == "upload" else
              "Сверка ранее выданного допуска. Содержимое файла не отправляется.")
    if "setupRef" in view:
        wizard.require(view["canonicalContext"].isprintable(), "INVALID_CONTEXT")
        effect += "\nКонтекст " + view["canonicalContext"]
    details = "\n".join((
        effect,
        f"Подключение {view['connectionRef']} · цель {view['targetRef']}",
        f"{reference} · до {view['expiresAt']}",
        f"Сервер TLS {endpoint['tlsServerName']} · SHA-256 CA",
        endpoint["certificateAuthoritySHA256"],
    ))
    return Approval(action, reference, binding, info, details)


def review(fields, action):
    wizard.require(action in ("upload", "observe"), "UNSUPPORTED_OPERATION")
    args = parameters(fields, action)
    client = identity if args.operation == IDENTITY else secret
    view, permit, endpoint, *_ = client.admission_input(args.admission_file)
    content = b""
    if action == "upload":
        destination, content = material(args)
        wizard.require(all(view[key] == value for key, value in destination.items()), "DESTINATION_CHANGED")
    return snapshot(action, view, permit, endpoint, content)


def reserve(reference):
    """Запрещает повтор по той же ссылке после разрыва связи или перезапуска мастера."""
    directory = Path.home() / ".kodex-kubernetes-uploads"
    directory.mkdir(mode=0o700, exist_ok=True)
    wizard.private_directory(directory)
    with os.fdopen(os.open(directory / wizard.checksum(reference.encode()),
                           os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, 0o600), "wb") as stream:
        os.fsync(stream.fileno())
    wizard.sync_directory(directory)


def deliver(fields, approved):
    wizard.require(approved.action in ("upload", "observe"), "UNSUPPORTED_OPERATION")
    args = parameters(fields, approved.action)
    client = identity if args.operation == IDENTITY else secret

    def confirm(view, permit, endpoint, content):
        wizard.require(snapshot(args.command, view, permit, endpoint, content) == approved, "DELIVERY_CHANGED")
        if args.command == "upload":
            reserve(approved.reference)

    result = client.upload(args, before_send=confirm)
    return f"{approved.reference} · {result['state']}\n{STATUS[result['state']]}"


class Panel:
    """Диалог мастера с одним исполнителем, без доступа рабочего потока к Tk."""

    def __init__(self, parent, title, intro):
        import tkinter as tk
        from tkinter import ttk
        self.window = tk.Toplevel(parent)
        self.window.title("Kodex · " + title)
        self.window.transient(parent)
        self.window.grab_set()
        self.page = ttk.Frame(self.window, padding=12)
        self.page.pack(fill="both", expand=True)
        self.page.columnconfigure(1, weight=1)
        self.values, self.controls = {}, []
        self.pending = False
        self.status = tk.StringVar(self.window, intro)
        ttk.Label(self.page, textvariable=self.status, wraplength=690, justify="left").grid(
            row=0, column=0, columnspan=3, sticky="w", pady=6)
        self.window.protocol("WM_DELETE_WINDOW", self.close)

    def close(self):
        if not self.pending:
            self.window.destroy()

    def field(self, key, title, *, path=False, options=(), initial="", readonly=False):
        import tkinter as tk
        from tkinter import filedialog, ttk

        row = self.page.grid_size()[1]
        ttk.Label(self.page, text=title).grid(row=row, column=0, sticky="w", padx=3)
        value = self.values[key] = tk.StringVar(self.window, initial)
        if options:
            field = ttk.Combobox(self.page, textvariable=value, state="readonly", values=options)
            field.current(0)
        else:
            field = ttk.Entry(self.page, textvariable=value, width=64, state="readonly" if readonly else "normal")
        field.grid(row=row, column=1, sticky="ew", padx=6, pady=3)
        self.controls.append(field)
        if path:
            def choose():
                dialog = filedialog.askdirectory if path == "directory" else filedialog.askopenfilename
                item = dialog(parent=self.window, title=title)
                if item:
                    value.set(item)
            button = ttk.Button(self.page, text="Обзор…", command=choose)
            button.grid(row=row, column=2)
            self.controls.append(button)
        return field

    def buttons(self, actions, command):
        from tkinter import ttk
        row = ttk.Frame(self.page)
        row.grid(row=self.page.grid_size()[1], column=0, columnspan=3, sticky="ew", pady=7)
        result = {}
        for key, title in actions.items():
            button = ttk.Button(row, text=title, command=lambda action=key: command(action))
            button.pack(side="left", padx=3)
            self.controls.append(button)
            result[key] = button
        return result

    def fields(self):
        return {key: value.get() for key, value in self.values.items()}

    def refresh(self):
        pass

    def run(self, task, done, error, progress):
        if self.pending:
            return
        self.pending = True
        for control in self.controls:
            control.state(["disabled"])
        self.status.set(progress)
        result = queue.Queue()

        def worker():
            try:
                result.put((True, task()))
            except Exception:
                # Исходные исключения могут содержать данные файла и сведения сети.
                result.put((False, None))

        def poll():
            if result.empty():
                self.window.after(80, poll)
                return
            thread.join()
            self.pending = False
            for control in self.controls:
                control.state(["!disabled"])
            self.refresh()
            success, data = result.get_nowait()
            if success:
                done(data)
            else:
                self.status.set(error)

        thread = threading.Thread(target=worker)
        thread.start()
        self.window.after(80, poll)


class MaterialPanel(Panel):
    def __init__(self, parent):
        super().__init__(parent, "Файлы Kubernetes",
                         "Выберите локальный файл 0600. Перенесите метаданные в раздел «Интеграции». "
                         "Скачайте только свой допуск и закройте доступ другим пользователям в свойствах файла.")
        self.field("operation", "Содержимое или операция", options=(IDENTITY, *secret.OPERATIONS))
        self.identity_controls = [
            self.field("source", "Исходный kubeconfig", path=True, readonly=True),
            self.field("context", "Локальный контекст"),
            self.field("canonical", "Контекст из Control Center"),
        ]
        self.actions = self.buttons({"export": ACTIONS["export"]}, self.choose)
        self.field("file", "Экспорт, Secret или patch (JSON)", path=True, readonly=True)
        self.patch_controls = [
            self.field("namespace", "Пространство имён"),
            self.field("name", "Имя Secret"),
            self.field("secret_type", "Тип Secret", initial="Opaque"),
            self.field("patch_type", "Вид изменения", options=("JSON", "MERGE", "STRATEGIC")),
        ]
        self.actions.update(self.buttons({"inspect": ACTIONS["inspect"]}, self.choose))
        self.field("destination", "Назначение", readonly=True)
        self.field("digest", "SHA-256", readonly=True)
        self.field("size", "Размер в байтах", readonly=True)
        self.field("admission", "Одноразовый допуск (0600)", path=True, readonly=True)
        self.actions.update(self.buttons({key: ACTIONS[key] for key in ("upload", "observe")}, self.choose))
        self.inspected = None
        for key in ("operation", "file", "source", "context", "canonical", "namespace", "name", "secret_type", "patch_type"):
            self.values[key].trace_add("write", self.invalidate)
        self.refresh()

    def invalidate(self, *_):
        self.inspected = None
        for key in ("destination", "digest", "size"):
            self.values[key].set("")
        self.refresh()

    def refresh(self):
        if self.pending:
            return
        operation = self.values["operation"].get()
        for control in (*self.identity_controls, self.actions["export"]):
            control.state(["!disabled" if operation == IDENTITY else "disabled"])
        for control in self.patch_controls:
            control.state(["!disabled" if operation == PATCH else "disabled"])
        self.actions["upload"].state(["!disabled" if self.inspected else "disabled"])

    def choose(self, action):
        from tkinter import filedialog, messagebox
        if self.pending:
            return
        fields = self.fields()
        output = None

        def inspected(info):
            if output:
                self.values["file"].set(output)
            self.inspected = info
            for key, value in (("destination", info.destination), ("digest", info.digest), ("size", info.size)):
                self.values[key].set(str(value))
            self.status.set("Укажите эти метаданные в Control Center. Выберите полученный одноразовый допуск.")
            self.refresh()

        def confirm(approved):
            if action == "upload" and approved.metadata != self.inspected:
                self.invalidate()
                self.status.set("Файл изменился. Получите метаданные заново и проверьте выданный допуск.")
                return
            if not messagebox.askokcancel(ACTIONS[action], "Сверьте цель и сертификат с доверенной установкой.",
                                          detail=approved.details, default="cancel", parent=self.window):
                self.status.set("Отменено до обращения к серверу.")
                return
            if action == "upload":
                self.invalidate()
            self.run(lambda: deliver(fields, approved), self.status.set, UNKNOWN, "Ожидаем ответ защищённого сервера…")

        if action in ("upload", "observe"):
            self.run(lambda: review(fields, action), confirm,
                     "Проверьте назначение, срок допуска, содержимое и права файлов. Для просроченного допуска откройте Control Center.",
                     "Сверяем допуск без обращения к сети…")
            return
        if action == "export":
            output = filedialog.asksaveasfilename(parent=self.window, title="Новый файл в личном каталоге 0700")
            if not output or not messagebox.askokcancel("Экспорт контекста", "Создать закрытый файл с данными доступа?",
                    detail=f"{fields['context']} → {fields['canonical']}\n{output}", default="cancel", parent=self.window):
                return
        self.invalidate()
        self.run(lambda: export_context(fields, output) if output else inspect_file(fields), inspected,
                 "Проверьте права, формат файла, параметры операции и наличие kubectl для экспорта.",
                 "Проверяем локальный файл…")
