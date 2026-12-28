"""Проверка трёх схем и адресное восстановление доступа к резервной копии."""

from dataclasses import dataclass
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile

import portable_wizard as wizard
from portable_operation import INVALID, OperationPanel, Review, Scope, digest, perform, receipt, reconcile, workspace
from portable_restore_targets import metadata

STEPS = {"check": "Проверить подключение к Control Plane", "control-plane": "Версии схемы Control Plane",
         "email-bridge": "Версии схемы почты", "internal-rpc-authority": "Версии схемы полномочий",
         "repair": "Восстановить права чтения резервной копии"}
ACTIONS = {"review": "Проверить", "apply": "Восстановить права…", "readback": "Сверить права"}
INTRO = ("Выберите закрытый файл миграций на доверенном узле с доступом к DNS и TLS выбранной БД. "
         "Версии проверяются только в существующей таблице Goose. Для ремонта остановите потребителей и копирование.")
SERVICES = {"control-plane": ("CONTROL_PLANE_POSTGRES_ADMIN_DSN_FILE", "control-plane-postgresql-rw"),
            "internal-rpc-authority": ("INTERNAL_RPC_AUTHORITY_POSTGRES_DSN_FILE", "internal-rpc-authority-postgresql-rw"),
            "email-bridge": ("EMAIL_BRIDGE_MIGRATION_DSN_FILE", "email-bridge-postgresql")}
INSPECT = "inspect-workspace-backup-acl"
REPAIR = "restore-workspace-backup-acl-reviewed"
EXPECTED = "CONTROL_PLANE_EXPECTED_BACKUP_ACL_SHA256"
SOURCE = wizard.ROOT / "services/internal"


@dataclass(frozen=True)
class Plan(Review):
    rows: tuple


def build(service, executable):
    env = {key: os.environ[key] for key in ("HOME", "PATH", "GOPATH", "GOMODCACHE", "GOCACHE", "GOTMPDIR", "TMPDIR")
           if key in os.environ}
    env.update(GOENV="off", GOWORK="off", GOTOOLCHAIN="local", GOPROXY="off", CGO_ENABLED="0", GOMAXPROCS="4")
    subprocess.run(["go", "build", "-mod=readonly", "-buildvcs=false", "-p=3", "-o", str(executable), "./cmd/cli"],
                   cwd=SOURCE / service, stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
                   env=env, timeout=180, check=True)


def connection(service, path, home):
    """Фиксирует только штатную проекцию миграций. Параметры подключения видит лишь дочерний процесс."""
    identity = metadata(path, 0o400)
    database = service.replace("-", "_")
    key, name = SERVICES[service]
    host = name + ".kodex-system.svc.cluster.local"
    raw = wizard.read_file(path, 16384, private=True).decode("ascii").removesuffix("\n")
    prefix = f"postgresql://{database}_migrator:"
    target = f"@{host}:5432/{database}?sslmode=verify-full&sslrootcert="
    match = re.fullmatch(re.escape(prefix) + r"([a-f0-9]{64})" + re.escape(target) + r"(/[a-zA-Z0-9_./-]+)", raw)
    wizard.require(match and identity == metadata(path, 0o400), INVALID)
    ca = wizard.path_of(match[2])
    wizard.require(ca.resolve(strict=True) == ca and ca.stat().st_uid in (0, os.getuid()) and not ca.stat().st_mode & 0o022,
                   INVALID)
    cert = wizard.read_file(ca, 1 << 20)
    wizard.require(cert and re.fullmatch(r"/[a-zA-Z0-9_./-]+", str(home)), INVALID)
    sealed = home / "dsn"
    for file, value in ((home / "ca.pem", cert), (sealed, (prefix + match[1] + target + str(home / "ca.pem")).encode())):
        with os.fdopen(os.open(file, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o400), "wb") as stream:
            stream.write(value)
    env = {key: str(sealed), "HOME": str(home)}
    if service == "internal-rpc-authority":
        env["INTERNAL_RPC_AUTHORITY_POSTGRES_TLS_SERVER_NAME"] = host
    return env, (identity, ca, wizard.checksum(cert)), host


def run(executable, command, env, expected=""):
    wizard.require(command in ("check", "status", INSPECT, REPAIR) and
                   (bool(wizard.HEX.fullmatch(expected)) if command == REPAIR else not expected), INVALID)
    options = {EXPECTED: expected} if command == REPAIR else {"PGOPTIONS": "-c default_transaction_read_only=on"}
    result = subprocess.run([str(executable), command], env={**env, **options}, stdin=subprocess.DEVNULL,
                            stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=100, check=True)
    return result.stderr if command == "status" else result.stdout


def versions(service, raw):
    known = sorted(file.name for file in (SOURCE / service / "cmd/cli/migrations").glob("*.sql"))
    pattern = (r"(?m)^(?:\d{4}/\d\d/\d\d \d\d:\d\d:\d\d )? +"
               r"(Pending|[A-Z][a-z]{2} [A-Z][a-z]{2} [ \d]\d \d\d:\d\d:\d\d \d{4}) +-- (\d{14}_[a-z0-9_]+\.sql)$")
    rows = re.findall(pattern, raw.decode("utf-8"))
    wizard.require(known and [name for _, name in rows] == known, INVALID)
    records = [name[:14] for state, name in rows if state != "Pending"]
    return (f"{STEPS[service]} · последняя применённая версия {records[-1] if records else 'отсутствует'}. "
            f"В поставке {known[-1][:14]}. Ожидают применения {len(rows) - len(records)} из {len(rows)}.")


def catalog(raw):
    data = json.loads(raw, object_pairs_hook=wizard.unique_fields)
    wizard.require(isinstance(data, dict) and set(data) == {"version", "target", "digest", "missing", "expected"}
                   and type(data["version"]) is int and 10**13 <= data["version"] < 10**14
                   and all(wizard.HEX.fullmatch(data[name]) for name in ("target", "digest"))
                   and type(data["expected"]) is int and 0 < data["expected"] <= 100000
                   and isinstance(data["missing"], list) and len(data["missing"]) <= data["expected"]
                   and all(re.fullmatch(r"(SELECT|USAGE|CONNECT) (control_plane|public|schema|database|default)\.[a-z0-9_]{1,63}",
                                        line) for line in data["missing"])
                   and len(data["missing"]) == len(set(data["missing"])), INVALID)
    return data


def execute(action, fields, approved=None):
    step = next(key for key, label in STEPS.items() if label == fields["step"])
    wizard.require(action in ACTIONS and (step == "repair" or action == "review"), INVALID)
    service = step if step in SERVICES else "control-plane"
    folder = workspace(fields["directory"]) if step == "repair" else None
    with tempfile.TemporaryDirectory(prefix="kodex-database-") as directory:
        home = Path(directory)
        executable = home / "cli"
        build(service, executable)
        env, pins, host = connection(service, wizard.path_of(fields["file"]), home)
        if step == "check":
            wizard.require(run(executable, step, env).strip() == b"PostgreSQL connection check completed", INVALID)
            return "Соединение с Control Plane проверено по TLS."
        if step != "repair":
            return versions(service, run(executable, "status", env))

        def validate():
            identity, ca, checksum = pins
            wizard.require(identity == metadata(identity[0], 0o400) and
                           wizard.checksum(wizard.read_file(ca, 1 << 20)) == checksum, INVALID)

        def inspect():
            validate()
            state = catalog(run(executable, INSPECT, env))
            group = Scope("database-acl", state["target"], digest([host, pins[2], state["version"], state["expected"]]))
            return state, group

        if action == "readback":
            with wizard.lock_directory(folder):
                data, scope = inspect()
                if not data["missing"]:
                    reconcile(folder, scope, step, "VERIFIED", data)
                return (f"Версия {data['version']}. Недостающих прав {len(data['missing'])} из {data['expected']}.\n"
                        + receipt(folder, scope, STEPS))

        data, scope = inspect()
        rows = tuple(data["missing"])
        if not rows:
            wizard.require(action == "review", INVALID)
            return f"Версия {data['version']}. Все права доступны ({data['expected']})."
        details = (f"{host} · схема {data['version']} · цель {data['target'][:16]}\n"
                   f"Для kodex_backup_reader отсутствуют {len(rows)} из {data['expected']} прав. "
                   "Сверьте список и подтвердите остановку потребителей и резервного копирования. "
                   "Штатная процедура повторно назначит права версии, включая права по умолчанию. "
                   "В ранних версиях она сначала отзывает SELECT в той же транзакции.")
        plan = Plan(step, details, (scope, folder, pins, data["digest"]), rows)
        if action == "review":
            return plan

        def apply():
            result = catalog(run(executable, REPAIR, env, data["digest"]))
            wizard.require(not result["missing"] and all(result[k] == data[k] for k in ("target", "version", "expected")),
                           INVALID)
            return "Права восстановлены и сверены в транзакции. Для независимой проверки выберите «Сверить права»."

        return perform(folder, scope, plan, approved, apply, validate=validate)


class DatabasePanel(OperationPanel):
    def __init__(self, parent):
        from tkinter.scrolledtext import ScrolledText
        super().__init__(parent, "Базы данных и права копии", INTRO)
        self.field("step", "Операция", options=list(STEPS.values()))
        self.field("file", "Файл dsn роли миграций (0400)", path=True, readonly=True)
        index = self.page.grid_size()[1]
        self.field("directory", "Личный журнал (0700)", path="directory", readonly=True)
        self.journal = self.page.grid_slaves(row=index)
        self.preview = ScrolledText(self.page, height=6, width=70, wrap="word", state="disabled")
        self.preview.grid(row=self.page.grid_size()[1], column=0, columnspan=3, sticky="ew")
        self.bind(ACTIONS, execute, INTRO)

    def refresh(self):
        super().refresh()
        repair = self.values["step"].get() == STEPS["repair"]
        for widget in self.journal + [self.preview]:
            widget.grid() if repair else widget.grid_remove()
        self.action_buttons["readback"].state(["!disabled" if repair and not self.pending else "disabled"])
        self.preview.configure(state="normal")
        self.preview.delete("1.0", "end")
        if self.approved:
            self.preview.insert("1.0", "\n".join(self.approved.rows))
        self.preview.configure(state="disabled")
