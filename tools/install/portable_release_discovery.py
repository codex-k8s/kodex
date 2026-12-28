"""Поиск тега и ограниченная проверка подписанного выпуска без доступа к кластеру."""

from dataclasses import dataclass
from pathlib import Path
import re
import tempfile

import portable_release_acquisition as release
import portable_wizard as wizard
from portable_kubernetes import Panel

ACTIONS = {"discover": "Найти тег", "poll": "Проверить выпуск",
           "record": "Проверить и сохранить…", "status": "Прочитать проверку"}
CHANNELS = {"stable": "Стабильный", "rc": "С релиз-кандидатами"}
MESSAGES = {
    "TAG_DISCOVERED": "Тег найден. Подпись и файлы нужно проверить отдельно.",
    "NO_RELEASE_TAGS": "Подходящих тегов нет.",
    "NO_NEWER_RELEASE": "Подходящего обновления нет.",
    "SAME_SCHEMA_CANDIDATE": "Подпись, профиль и версии схем проверены. Установка не запускалась.",
    "PROFILE_MISMATCH": "Профили выпуска и установки отличаются.",
    "SCHEMA_CHANGE_REQUIRES_PLAN": "Версии схем отличаются. Нужен отдельный план перехода.",
    "INSTALLED_VERSION_UNKNOWN": "Не удалось сравнить версии. Уточните установленный тег.",
    "CONFIGURATION_CHANGED": "Канал, тег или снимок изменились. Выполните новую проверку.",
    "STALE_CHECK": "Результат устарел. Выполните новую проверку.",
    "NOT_CHECKED": "Сохранённой проверки нет.",
    "CHECK_FAILED": "Предыдущая проверка завершилась ошибкой. Проверьте доступ и повторите проверку.",
}
FAILED = ("Проверка не подтверждена. Сверьте канал, тег, доступ к GitHub и права на файлы. "
          "Если сохраняли результат, нажмите «Прочитать проверку».")


@dataclass(frozen=True)
class Result:
    summary: str
    selection: tuple | None = None


def describe(report):
    status = report["status"]
    summary = MESSAGES[status]
    if status in ("NO_RELEASE_TAGS", "CONFIGURATION_CHANGED", "STALE_CHECK", "CHECK_FAILED", "NOT_CHECKED"):
        return Result(summary)
    candidate = report if status == "TAG_DISCOVERED" else report["candidate"]
    tag, source = candidate["tag"], candidate["sourceSHA"]
    wizard.require(tag and tag.isprintable() and len(tag.encode()) <= 1024 and re.fullmatch("[a-f0-9]{40}", source),
                   "RELEASE_REJECTED")
    lock = candidate.get("releaseLockSHA256")
    wizard.require(status == "TAG_DISCOVERED" or wizard.HEX.fullmatch(lock), "RELEASE_REJECTED")
    summary += f"\n{tag} · {source}"
    if lock:
        summary += f"\nSHA-256 файла версий · {lock}"
    return Result(summary, (tag, source, lock) if status in ("TAG_DISCOVERED", "SAME_SCHEMA_CANDIDATE") else None)


def check(action, fields):
    channel = fields["channel"]
    wizard.require(action in ACTIONS and channel in CHANNELS, "UNKNOWN_OPERATION")
    options = ["--channel", channel]
    if fields["tag"]:
        tag = fields["tag"]
        wizard.require(tag.isprintable() and not tag.startswith("-") and len(tag.encode()) <= 1024, "RELEASE_TAG")
        options += ["--tag", tag]
    if action != "discover":
        path = wizard.path_of(fields["snapshot"])
        wizard.require(path.name == "installation-release.json", "STAGE_INSTALLATION")
        installed = release.pin(str(path.parent))
        snapshot = release.read_assets(installed, {path.name: 8192})
        options += ["--installed", str(path)]
    if action in ("record", "status"):
        parent = release.pin(fields["directory"])
        directory = parent.path / "desktop-release-check"
        if action == "record":
            directory.mkdir(mode=0o700, exist_ok=True)
        elif not directory.exists():
            return describe({"status": "NOT_CHECKED"})
        state = release.pin(str(directory))
        options += ["--state-dir", str(directory)]
    with tempfile.TemporaryDirectory(prefix="kodex-discovery-") as raw:
        def invoke(operation):
            return release.run_verifier(Path(raw), ["node", str(release.VERIFIER), operation, *options])
        report = invoke(action)
        if action == "record":
            wizard.require(invoke("status") == report, "RELEASE_CHANGED")
        if action in ("record", "status"):
            actual = release.pin(str(directory))
            wizard.require((actual.device, actual.inode) == (state.device, state.inode), "RELEASE_CHANGED")
        if action != "discover":
            current = release.pin(str(path.parent))
            wizard.require((current.device, current.inode) == (installed.device, installed.inode) and
                           release.read_assets(current, {path.name: 8192}) == snapshot, "RELEASE_CHANGED")
        return describe(report)


class DiscoveryPanel(Panel):
    def __init__(self, parent, select):
        super().__init__(parent, "Найти выпуск",
                         "Оставьте тег пустым для выбора старшей версии канала на GitHub. Для поиска снимок не нужен. "
                         "Для проверки укажите installation-release.json. Личный отчёт не меняет отчёт Control Center.")
        self.select = select
        self.field("channel", "Канал", options=tuple(CHANNELS.values()))
        self.field("tag", "Точный тег при необходимости")
        self.field("snapshot", "Снимок установки", path=True, readonly=True)
        self.field("directory", "Папка локального отчёта (0700)", path="directory", readonly=True)
        self.actions = self.buttons(ACTIONS, self.start)
        self.use = self.buttons({"use": "Перенести тег в раздел «Выпуск»"}, self.start)["use"]
        self.selection = None
        for value in self.values.values():
            value.trace_add("write", self.invalidate)
        self.refresh()

    def refresh(self):
        self.use.state(["!disabled" if self.selection and not self.pending else "disabled"])

    def invalidate(self, *_):
        self.selection = None
        self.status.set("Выберите поиск, проверку или чтение локального отчёта.")
        self.refresh()

    def start(self, action):
        from tkinter import messagebox
        if action == "use":
            if self.selection and not self.pending:
                self.select(self.selection)
                self.close()
            return
        fields = self.fields()
        fields["channel"] = next(key for key, label in CHANNELS.items() if label == fields["channel"])
        if action == "record" and not messagebox.askokcancel(
                "Обновить локальный отчёт", f"Канал · {fields['channel']}\nСнимок · {fields['snapshot']}\n"
                f"Папка · {fields['directory']}/desktop-release-check\n"
                "Новая проверка заменит предыдущий локальный отчёт даже при ошибке проверки выпуска.",
                parent=self.window, default="cancel"):
            return

        def done(result):
            self.status.set(result.summary)
            self.selection = result.selection
            self.refresh()

        self.selection = None
        self.run(lambda: check(action, fields), done, FAILED, "Проверка выпуска…")
