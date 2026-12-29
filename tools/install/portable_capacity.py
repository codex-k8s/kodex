"""Локальные ресурсы. Мастер применяет только проверенный оператором план."""

from dataclasses import dataclass
import json
import os
from pathlib import Path
import re
import stat
import subprocess
import tempfile

import portable_wizard as wizard
from portable_kubernetes import Panel, _module

cpu = _module("local-postgresql-cpu")
reserve = _module("local-root-reserve")
storage = _module("local-node-storage")
HELPER = Path("/usr/local/libexec/kodex-local-storage-operator.py")
ACTIONS = {"plan": "Подготовить план", "apply": "Применить…", "observe": "Сверить состояние"}
OPERATIONS = {
    "cpu": "PostgreSQL · поднять лимит с 2 до 4 CPU",
    "reserve": "Корневой раздел /dev/md3 · уменьшить резерв до 1 %",
    "apply": "Том server-0 · перенести на /data",
    "resume": "Том server-0 · продолжить переключение",
    "repair-boot": "Том server-0 · исправить загрузку",
    "retire": "Том server-0 · удалить прежнюю копию",
    "rollback": "Том server-0 · вернуть на исходный диск",
}
RISKS = {
    "cpu": "Перезапуск единственного PostgreSQL прервёт работу платформы. Нужна проверенная копия.",
    "reserve": "Сократится аварийный запас блоков для администратора. Свободное место может измениться не сразу.",
    "apply": "Перенос остановит серверный узел. Завершите задания, проверьте копию и доступ к консоли узла.",
    "resume": "Только после прерывания на этапе SWITCHING. Серверный узел будет запущен с нового диска.",
    "repair-boot": "Меняется защита загрузки остановленного узла. Проверьте копию и доступ к консоли.",
    "retire": "После проверки активного тома старая копия будет удалена безвозвратно. Нужна независимая копия.",
    "rollback": "Возврат остановит узел. Потребуется место для актуальных данных на исходном диске.",
}
PHASES = {
    "resume": {"SWITCHING"}, "repair-boot": {"VERIFIED", "RETIRED"},
    "retire": {"VERIFIED", "RETIRED"}, "rollback": {"PREPARED", "NODE_STOPPED", "COPY_VERIFIED",
                                          "SWITCHING", "SWITCHED", "NODE_STARTING", "VERIFIED", "RETIRED"},
}
UNKNOWN = "Результат не подтверждён. Не повторяйте действие. Сверьте состояние и журнал в том же каталоге."
DENIED = ("Проверка отклонена. Сверьте локальный профиль, каталог 0700, версию и права на операцию. "
          "Для тома нужен установленный администратором обработчик точной версии.")


@dataclass(frozen=True)
class Plan:
    operation: str
    sha: str
    pins: dict

    def summary(self):
        return OPERATIONS[self.operation] + (" · " + self.sha if self.sha else "") + "\n" + RISKS[self.operation] + "\n" + json.dumps(
            self.pins, ensure_ascii=False, indent=2, sort_keys=True)


def storage_command(mode, sha="", pins=None):
    # Не запускаем изменяемый файл рабочей копии с правами root.
    for path in [*HELPER.parents, HELPER]:
        info = path.lstat()
        wizard.require(info.st_uid == 0 and not info.st_mode & 0o022 and
                       (stat.S_ISREG(info.st_mode) if path == HELPER else stat.S_ISDIR(info.st_mode)),
                       "HOST_TOOL_UNTRUSTED")
    wizard.require(HELPER.read_bytes() == Path(storage.__file__).read_bytes(), "HOST_TOOL_CHANGED")
    command = ["/usr/bin/sudo", "-n", "/usr/bin/python3", "-I", "-B", str(HELPER), mode]
    if mode in ("audit", "apply", "resume", "repair-boot"):
        wizard.require(re.fullmatch("[a-f0-9]{40}", sha), "INVALID_SOURCE")
        command.extend(["--expected-sha", sha])
    if pins is not None:
        command.extend(["--expected-fingerprint", pins["fingerprint"]])
        if mode in PHASES:
            command.extend(["--expected-journal", pins["journalDigest"]])
    done = subprocess.run(command, cwd="/", env=storage.ENV, stdin=subprocess.DEVNULL,
                          capture_output=True, timeout=3600)
    wizard.require(done.returncode == 0 and len(done.stdout) <= 65536, "HOST_TOOL_FAILED")
    result = json.loads(done.stdout.splitlines()[-1], object_pairs_hook=wizard.unique_fields)
    wizard.require(result.get("status") == "PASS", "HOST_TOOL_UNKNOWN")
    return {k: result[k] for k in ("phase", "fingerprint", "journalDigest", "sourceSha",
                                    "sourceBytes", "availableTargetBytes", "pinnedImageCount") if k in result}


def postgres(mode, pins=None):
    argv = ["--mode", mode]
    if pins:
        for key in ("statefulset_uid", "image", "storage_sha256", "pod_uid", "spec_sha256"):
            if mode == "apply" or key not in ("pod_uid", "spec_sha256"):
                argv.extend(["--expected-" + key.replace("_", "-"), pins[key]])
        if mode == "apply":
            argv.append("--confirm-postgresql-restart")
    wizard.read_file(Path(cpu.KUBECONFIG), 2**20, private=True)
    with tempfile.TemporaryDirectory(prefix="kodex-cpu-") as directory:
        return cpu.execute(cpu.Kubectl(Path(directory)), cpu.arguments(argv))


def prepare(op, sha):
    wizard.require(op in OPERATIONS, "OPERATION_INVALID")
    if op == "cpu":
        pins = postgres("preflight")
    elif op == "reserve":
        pins = reserve.execute("audit")
    elif op == "apply":
        pins = storage_command("audit", sha)
    else:
        pins = storage_command("preview")
        wizard.require(pins["phase"] in PHASES[op], "WRONG_PHASE")
        if op in ("resume", "repair-boot"):
            wizard.require(re.fullmatch("[a-f0-9]{40}", sha), "INVALID_SOURCE")
    return Plan(op, sha, pins)


def perform(plan):
    op, pins = plan.operation, plan.pins
    if op == "cpu":
        return postgres("apply", pins)
    if op == "reserve":
        output = reserve.execute("apply", pins["fingerprint"])
        wizard.require(output["status"] == "PASS", "RESERVE_UNKNOWN")
        return output
    return storage_command(op, plan.sha, pins)


def observe(op, intent):
    # Сверка после сбоя не выполняет команду изменения повторно.
    if op == "cpu":
        return postgres("readback", intent["pins"]) if intent else postgres("preflight")
    if op == "reserve":
        state = reserve.snapshot()
        blocks = state["binding"]["superblock"]["Reserved block count"]
        return {"device": reserve.DEVICE, "reservedBlocks": blocks, "availableBytes": state["availableBytes"],
                "expectedBlocks": reserve.NEW_RESERVE}
    status = storage_command("preview")
    if status["phase"] in ("VERIFIED", "RETIRED"):
        status = storage_command("readback")
    if intent:
        wizard.require(status["fingerprint"] == intent["pins"]["fingerprint"], "JOURNAL_CHANGED")
    return status


def execute(action, fields, approved=None):
    op = next(k for k, label in OPERATIONS.items() if label == fields["operation"])
    sha = fields["sha"].strip() if op in ("apply", "resume", "repair-boot") else ""
    directory = wizard.path_of(fields["directory"])
    wizard.private_directory(directory)
    with wizard.lock_directory(directory):
        intent = directory / ("capacity-" + op + ".json")
        if action == "observe":
            return observe(op, wizard.read_json(intent) if intent.exists() else None)
        wizard.require(not intent.exists(), "ALREADY_ATTEMPTED")
        if action == "plan":
            return prepare(op, sha)
        wizard.require(action == "apply" and approved and approved.operation == op and approved.sha == sha,
                       "NO_APPROVAL")
        # Действие берёт данные только из живого плана. Журнал служит для сверки.
        wizard.write_json(intent, vars(approved))
        result = perform(approved)
        wizard.write_json(directory / ("capacity-" + op + "-result.json"), result)
        return result


class CapacityPanel(Panel):
    def __init__(self, parent):
        from tkinter.scrolledtext import ScrolledText
        super().__init__(parent, "Ресурсы локального стенда", "")
        self.plan = None
        self.field("operation", "Изменение", options=tuple(OPERATIONS.values()))
        self.field("directory", "Каталог попытки (0700)", path="directory", readonly=True)
        self.sha = self.field("sha", "SHA исходников для тома")
        self.actions = self.buttons(ACTIONS, self.start)
        self.details = ScrolledText(self.page, width=82, height=13, state="disabled", wrap="word")
        self.details.grid(row=self.page.grid_size()[1], column=0, columnspan=3, sticky="nsew")
        for value in self.values.values():
            value.trace_add("write", self.invalidate)
        self.invalidate()

    def operation(self):
        return next(key for key, label in OPERATIONS.items() if label == self.values["operation"].get())

    def invalidate(self, *_):
        self.plan = None
        self.status.set("Только локальный k3d-kodex. " + RISKS[self.operation()])
        self.display("Для каждой попытки выберите отдельный каталог. После перерыва откройте прежний и сверьте состояние.")
        self.refresh()

    def display(self, text):
        self.details.configure(state="normal")
        self.details.delete("1.0", "end")
        self.details.insert("1.0", text)
        self.details.configure(state="disabled")

    def refresh(self):
        self.sha.state(["!disabled" if self.operation() in ("apply", "resume", "repair-boot")
                        and not self.pending else "disabled"])
        self.actions["apply"].state(["!disabled" if self.plan and not self.pending else "disabled"])

    def start(self, action):
        from tkinter import messagebox
        fields, approved = self.fields(), self.plan
        if action == "apply" and (not approved or not messagebox.askokcancel(
                "Подтвердите изменение локального стенда", approved.summary(),
                parent=self.window, default=messagebox.CANCEL)):
            return
        self.plan = None
        self.display("")
        self.run(lambda: execute(action, fields, approved), self.done, UNKNOWN if action == "apply" else DENIED,
                 "Идёт проверка и изменение ресурсов…" if action == "apply" else "Читаю состояние стенда…")

    def done(self, value):
        if isinstance(value, Plan):
            self.display(value.summary())
            if value.operation == "cpu" and not value.pins["restart_required"]:
                self.status.set("Уже установлено 4 CPU. Перезапуск не требуется.")
            else:
                self.plan = value
                self.status.set("Проверьте цель, значения и последствия до подтверждения.")
        else:
            self.status.set("Сверьте полученные значения с планом и записью попытки.")
            self.display(json.dumps(value, indent=2, ensure_ascii=False))
        self.refresh()
