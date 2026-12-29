"""Разовое резервное копирование, хранение и отдельная проба через штатный контроллер."""

from dataclasses import dataclass
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile

import portable_backup_catalog as catalog
import portable_restore_targets as targets
import portable_restore_authority as authority
import portable_wizard as wizard
from portable_operation import Scope, digest, INVALID, OperationPanel, Pending, Review, perform, prior, receipt, workspace

INTRO = ("Выберите файл 0400 в личном каталоге 0700. Сверьте все ID в списке удаления и разрешение "
         "владельца. Для восстановления нужен отдельный стенд и действующий допуск.")
STEPS = {"backup-reviewed": "Создать копию и применить правила хранения",
         "retain-reviewed": "Применить правила хранения",
         "restore-drill-reviewed": "Восстановить в изолированные цели стенда"}
ACTIONS = {"review": "Проверить план", "apply": "Выполнить…", "receipt": "Последняя попытка"}
RESTORE = "restore-drill-reviewed"
BACKUP = "backup-reviewed"
PARTIAL = "BACKUP_VERIFIED_RETENTION_UNCONFIRMED"
PARTIAL_NOTICE = ("Копия проверена. Завершение правил хранения не подтверждено. "
                  "Сверьте каталог по ID и проверьте список удаления отдельно. Не повторяйте создание копии.")
PREVIEWS = {BACKUP: "inspect-backup-policy", "retain-reviewed": "inspect-retention"}


@dataclass(frozen=True)
class Plan(Review):
    rows: tuple


def call(executable, command, env):
    wizard.require(command in (*PREVIEWS, *PREVIEWS.values()), INVALID)
    result = subprocess.run([str(executable), command], env=env, cwd=executable.parent,
                            stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
                            timeout=21720 if command in STEPS else 180, check=False, umask=0o077)
    wizard.require(len(result.stdout) <= targets.LIMIT, INVALID)
    data = json.loads(result.stdout, object_pairs_hook=wizard.unique_fields) if result.stdout else None
    if result.returncode:
        wizard.require(command == BACKUP and result.returncode == 1 and isinstance(data, dict)
                       and data.get("status") == PARTIAL, INVALID)
    else:
        wizard.require(command != BACKUP or not isinstance(data, dict) or "status" not in data, INVALID)
    return data


def environment(step, fields, home):
    name = next(key for key, label in targets.ENVIRONMENTS.items() if label == fields["environment"])
    prefix, revision = fields["prefix"], fields["revision"]
    wizard.require(0 < len(prefix) <= 256 and re.fullmatch(r"[A-Za-z0-9_.-]+(/[A-Za-z0-9_.-]+)*", prefix)
                   and ".." not in prefix and "." not in prefix.split("/") and targets.DIGEST.fullmatch(revision)
                   and revision != "sha256:" + "0"*64 and step in PREVIEWS, INVALID)
    file = "credentials.json" if step == BACKUP else "repository.json"
    identity = targets.protected_path(fields["file"], file, INVALID)
    env = dict(PATH=os.environ.get("PATH", os.defpath), HOME=home, AWS_EC2_METADATA_DISABLED="true",
               DEPLOYMENT_ENVIRONMENT=name, BACKUP_CONTROLLER_REPOSITORY_PREFIX=prefix,
               BACKUP_CONTROLLER_RELEASE_REVISION=revision, BACKUP_CONTROLLER_WORK_DIRECTORY=home)
    key = "BACKUP_CONTROLLER_CREDENTIALS_FILE" if step == BACKUP else "BACKUP_CONTROLLER_REPOSITORY_CREDENTIALS_FILE"
    env[key] = str(identity[0])
    return catalog.Repository(name, prefix, revision, identity), env


def retention_plan(step, fields, folder, executable, source, env):
    days, keep = fields["days"], fields["keep"]
    wizard.require(all(re.fullmatch("[1-9][0-9]{0,3}", text) for text in (days, keep)) and
                   int(days) <= 3650 and int(keep) <= 1000, INVALID)
    env.update(BACKUP_CONTROLLER_RETENTION_MINIMUM_AGE=str(24*int(days)) + "h", BACKUP_CONTROLLER_RETENTION_KEEP=keep)
    data = call(executable, PREVIEWS[step], env)
    catalog.exact(data, "digest", "delete", "remaining", "protected", "databases", "stores")
    digest = catalog.digest(data["digest"])
    ids = data["delete"]
    wizard.require(type(ids) is list and all(type(value) is str and targets.BACKUP.fullmatch(value) for value in ids)
                   and len(set(ids)) == len(ids) and type(data["protected"]) is bool
                   and not (data["protected"] and ids), INVALID)
    remaining = catalog.count(data["remaining"])
    wizard.require(not ids or remaining >= int(keep), INVALID)
    rows = []
    for key, label in (("databases", "База"), ("stores", "Хранилище")):
        values = data[key]
        wizard.require(type(values) is list and len(values) <= 16 and bool(values) == (step == BACKUP)
                       and all(type(value) is str and targets.NAME.fullmatch(value) for value in values)
                       and len(set(values)) == len(values), INVALID)
        rows.extend(label + " · " + value for value in values)
    rows.extend("Удаление · " + value for value in ids)
    details = (f"{STEPS[step]}\n{fields['environment']} · {source.prefix}\n"
               f"Минимальный возраст в днях · {days}. Сохранить не менее {keep}.\n"
               f"К удалению · {len(ids)}. Останется проверенных копий · {remaining}.\n{digest}")
    if data["protected"]:
        details += "\nПодтверждённой точки восстановления нет. Удаление запрещено."
    env["BACKUP_CONTROLLER_REVIEWED_RETENTION_SHA256"] = digest
    return Plan(step, details, (folder, source, digest, days, keep), tuple(rows))


def apply(plan, executable, env, group):
    folder, source = plan.binding[:2]
    source_id = source.identity
    wizard.require(source_id == targets.metadata(source_id[0], 0o400), INVALID)
    response = call(executable, plan.action, env)
    partial = plan.action == BACKUP and response.get("status") == PARTIAL
    catalog.exact(response, "digest", "backupId", *(("status",) if partial else ()))
    backup = response["backupId"]
    wizard.require(response["digest"] == plan.binding[2] and
                   (targets.BACKUP.fullmatch(backup) if plan.action == BACKUP else backup == ""), INVALID)
    outcome = (Pending(PARTIAL_NOTICE) if partial else
               ("Копия проверена. " if backup else "") + "Правила хранения проверены. Состав каталога подтверждён.")
    record = prior(folder, group)
    wizard.write_json(folder / f"{group}-{record['attempt']}.result.json", {"backupId": backup})
    wizard.sync_directory(folder)
    wizard.require(source_id == targets.metadata(source_id[0], 0o400), INVALID)
    message = outcome + ("\nID копии · " + backup if backup else "")
    return Pending(message) if isinstance(outcome, Pending) else message


def execute(action, fields, approved=None):
    step = next(key for key, title in STEPS.items() if title == fields["step"])
    folder = workspace(fields["directory"])
    if step == RESTORE:
        return authority.execute(action, fields, approved, folder)
    source, _ = environment(step, fields, "")
    key = digest([source.environment, source.prefix, str(source.identity[0])])
    pins = ["days", "keep"]
    group = Scope("s3-" + step, key, digest([source.revision, *(fields[name] for name in pins)]))
    if action == "receipt":
        text = receipt(folder, group, STEPS)
        record = prior(folder, group)
        if record:
            path = folder / f"{group}-{record['attempt']}.result.json"
            if record["state"] == "STARTED" and not os.path.lexists(path):
                return text
            backup = wizard.read_json(path)["backupId"]
            if step == BACKUP and record["state"] == "PENDING":
                text += "\n" + PARTIAL_NOTICE
            if backup:
                wizard.require(targets.BACKUP.fullmatch(backup), INVALID)
                text += "\nID копии · " + backup
        return text
    wizard.require(action in ("review", "apply") and all(shutil.which(name) for name in
                   ("pg_dump", "pg_restore", "createdb")), INVALID)
    with tempfile.TemporaryDirectory(prefix="kodex-backup-") as home:
        source, env = environment(step, fields, home)
        executable = Path(home) / "backup-controller"
        targets.build_controller(executable)
        plan = retention_plan(step, fields, folder, executable, source, env)
        wizard.require(source.identity == targets.metadata(source.identity[0], 0o400), INVALID)
        if action == "review":
            return plan
        return perform(folder, group, plan, approved, lambda: apply(plan, executable, env, group))


class BackupPanel(OperationPanel):
    def __init__(self, parent, fields):
        from tkinter.scrolledtext import ScrolledText
        super().__init__(parent, "Копирование и хранение в S3", INTRO)
        self.field("step", "Операция", options=list(STEPS.values()))
        self.field("directory", "Личный журнал (0700)", path="directory", readonly=True)
        self.field("environment", "Среда", options=("Стенд", "Рабочая"))
        self.field("revision", "SHA-256 выпуска")
        self.field("prefix", "Префикс копий", initial="kodex")
        self.file_label = self.page.grid_size()[1]
        self.field("file", "Файл доступа", path=True, readonly=True)
        self.field("days", "Минимум дней", initial="30")
        self.field("keep", "Сохранить копий", initial="14")
        start = self.page.grid_size()[1]
        self.field("context", "Контекст", options=[authority.drill.CONTEXT])
        self.field("kubeconfig", "Kubeconfig оператора", path=True, readonly=True)
        for key, label in (("targets_backup_id", "ID копии"), ("targets_restore_id", "ID пробы"),
                           ("targets_approval_id", "ID допуска"), ("target", "SHA-256 целей"),
                           ("manifest", "SHA-256 версии манифеста")):
            self.field(key, label, initial=fields.get(key, ""))
        self.rows = {widget: widget.grid_info()["row"] >= start for widget in self.page.winfo_children()
                     if widget.grid_info()["row"] >= self.file_label}
        self.preview = ScrolledText(self.page, height=5, width=70, wrap="word", state="disabled")
        self.preview.grid(row=self.page.grid_size()[1], column=0, columnspan=3, sticky="ew")
        self.bind(ACTIONS, execute, INTRO)

    def invalidate(self, *_):
        restore = self.values["step"].get() == STEPS[RESTORE]
        for widget, visible in self.rows.items():
            if visible == restore:
                widget.grid()
            else:
                widget.grid_remove()
        self.info = authority.HELP if restore else INTRO
        if not restore:
            self.page.grid_slaves(row=self.file_label, column=0)[0].configure(
                text="credentials.json" if self.values["step"].get() == STEPS[BACKUP] else "repository.json")
        super().invalidate()

    def refresh(self):
        super().refresh()
        self.preview.configure(state="normal")
        self.preview.delete("1.0", "end")
        if self.approved:
            self.preview.insert("1.0", "\n".join(self.approved.rows))
        self.preview.configure(state="disabled")
