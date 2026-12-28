"""Локальная подготовка ключей и восстановление проекции без передачи материала в PWA."""

import base64
from dataclasses import dataclass
import importlib
import json
import os
from pathlib import Path
import subprocess
import tempfile
import uuid

import portable_wizard as wizard
from portable_kubernetes import Panel

draft = importlib.import_module("draft-key-recovery")
ACTIONS = {
    "state": "Сверить состояние",
    "preserve": "Сохранить резерв…",
    "export": "Экспортировать резерв…",
    "restore": "Восстановить…",
    "prepare": "Подготовить смену…",
    "rotate": "Сменить ключ…",
    "keygen": "Создать пару SSH Compose…",
    "verify": "Проверить пару",
}
LOCAL = {"keygen", "verify"}
READ = {"state", "verify"}
FAILED = ("Результат не подтверждён. Проверьте права, контекст, ревизию и выбранные файлы. "
          "До повторной записи сверьте состояние или проверьте пару. Существующие файлы сохранены.")


def run(argv, data=None, cwd=None, timeout=100):
    env = {key: os.environ[key] for key in ("HOME", "PATH", "GOPATH", "GOMODCACHE", "GOCACHE", "TMPDIR")
           if key in os.environ}
    env.update(GOENV="off", GOWORK="off", GOTOOLCHAIN="local", GOPROXY="off", CGO_ENABLED="0",
               GOMAXPROCS="4", GOFLAGS="-mod=readonly -p=3 -buildvcs=false")
    result = subprocess.run(argv, input=data or b"", capture_output=True, cwd=cwd, timeout=timeout, env=env)
    wizard.require(result.returncode == 0, "KEY_OPERATION_UNCONFIRMED")
    return result.stdout


class Operator(draft.Operator):
    """Те же проверки CLI с ограниченным окружением дочерних процессов."""
    run = staticmethod(run)


@dataclass(frozen=True)
class Review:
    action: str
    details: str
    identity: tuple
    revision: int = 0


def directory(fields):
    path = wizard.path_of(fields["directory"])
    wizard.private_directory(path)
    return path


def location(path):
    info = path.lstat()
    return str(path), info.st_dev, info.st_ino


def record(path, review, status):
    # Журнал не содержит путей, хешей закрытых файлов и параметров подключения.
    wizard.write_json(path, {"action": review.action, "revision": review.revision, "status": status})


def perform(folder, review, approved, operation):
    wizard.require(review == approved, "KEY_PLAN_CHANGED")
    ref = "operation-" + uuid.uuid4().hex
    record(folder / (ref + ".json"), review, "STARTED")
    result = operation()
    record(folder / (ref + ".done.json"), review, "VERIFIED")
    return result


def signing(action, fields, approved=None):
    root = directory(fields)
    private, public = root / "owner-private.key", root / "owner-public.json"

    def verify():
        material = wizard.read_file(private, 64, private=True)
        trust = wizard.read_json(public)
        wizard.require(len(material) == 64 and len(trust) == 1, "SIGNING_FILES_INVALID")
        digest = wizard.checksum(material[32:])
        wizard.require(trust == {digest: base64.b64encode(material[32:]).decode()}, "PUBLIC_MAP_MISMATCH")
        return f"Открытый ключ в обоих файлах совпадает. SHA-256 · {digest}", None

    if action == "verify":
        return verify()
    wizard.require(action == "keygen" and not any(os.path.lexists(p) for p in (private, public)),
                   "NEW_OUTPUTS_REQUIRED")
    review = Review(action, f"Создать {private.name} и {public.name} в {root}.\n"
                    "Закрытый файл предназначен только для Control Plane. На узел передают открытый ключ.",
                    location(root))

    def generate():
        run(["go", "run", "./cmd/ssh-compose-owner-keygen", "--private-file", str(private),
             "--public-file", str(public)], cwd=wizard.ROOT / "libs/go/sshcompose")
        wizard.sync_directory(root)
        return verify()

    return review if approved is None else perform(root, review, approved, generate)


def status(summary):
    return f"ревизия {summary['revision']} · {summary['digest']}" if summary else "отсутствует"


def backup(operator, snapshot):
    summary = snapshot[2]
    value = operator.get("secret", operator.name(summary))
    if value is None:
        return None
    operator.validate_backup(value, snapshot, summary)
    return value["metadata"]["uid"]


def observe(operator, snapshot, serving, candidate):
    reserved = backup(operator, snapshot)
    operator.same(snapshot)
    wizard.require(operator.serving() == serving, "KEY_PROJECTION_CHANGED")
    current = serving[1] if serving else None
    confirmed = current == snapshot[2] and reserved and (not candidate or candidate == current)
    return (("Сверка пройдена." if confirmed else "Совпадение не подтверждено. Не начинайте новую смену.") +
            f"\nБрокер · {status(snapshot[2])}\nПроекция · {status(current)}\nРезерв · " +
            ("проверен" if reserved else "отсутствует") +
            (f"\nВыбранный файл · {status(candidate)}" if candidate else "")), None


def publish(operator, config, action, material, candidate, snapshot):
    # Исполнитель получает закрытый снимок проверенного файла. Повторного чтения исходного пути нет.
    with tempfile.TemporaryDirectory(prefix="kodex-key-plan-") as work:
        source = Path(work) / "keyring.json"
        source.write_bytes(material)
        source.chmod(0o400)
        argv = [str(wizard.ROOT / "tools/install/bootstrap-secret-drafts.sh"), action,
                "--context", config["context"], "--kubeconfig-file", config["kubeconfig"],
                "--keyring-file", str(source)]
        if action == "rotate":
            argv += ["--expected-revision", str(snapshot[2]["revision"])]
        run(argv, timeout=180)
    after = operator.snapshot()
    wizard.require(after[0] == snapshot[0] and after[1]["metadata"]["uid"] == snapshot[1]["metadata"]["uid"]
                   and after[2] == candidate and operator.serving()[:2] == (material, candidate)
                   and backup(operator, after), "KEY_READBACK_FAILED")
    operator.same(after)
    return f"Проекция, резерв и состояние брокера совпадают. {status(candidate)}", None


def drafts(action, fields, approved=None):
    wizard.require(action in ACTIONS and action not in LOCAL and wizard.CONTEXT_NAME.fullmatch(fields["context"]),
                   "KEY_ACTION_INVALID")
    config = {key: fields[key] for key in ("context", "kubeconfig")}
    with wizard.sealed_connection(config) as (pinned, hashes):
        operator = Operator(pinned["context"], pinned["kubeconfig"])
        snapshot, serving = operator.snapshot(), operator.serving()
        namespace, guard, current = snapshot
        wizard.require(current is not None, "RETAINED_MANIFEST_REQUIRED")
        material = candidate = None
        if action in ("rotate", "restore") or (action == "state" and fields["file"]):
            material, candidate = operator.canonical(wizard.path_of(fields["file"]))
        if action == "state":
            return observe(operator, snapshot, serving, candidate)
        folder = directory(fields)
        reserved = backup(operator, snapshot)
        rev = current["revision"]
        detail = f"{config['context']} · {draft.NAMESPACE} · {namespace}\nБрокер · {status(current)}\n"
        if action == "restore":
            wizard.require(not serving and current == candidate, "EXACT_RECOVERY_REQUIRED")
            detail += ("Создать отсутствующую проекцию. Сверить резерв или создать его при отсутствии. "
                       "Счётчики останутся без изменений.")
        elif action == "export":
            wizard.require(reserved, "BACKUP_REQUIRED")
            detail += f"Выгрузить проверенный резерв в {operator.name(current)}.json."
        elif action == "preserve" and reserved:
            wizard.require(not serving or serving[1] == current, "BROKER_ACK_REQUIRED")
            detail += "Сверить существующий резерв. В кластере изменений не будет."
            if not serving:
                detail += " Проекция отсутствует. Для её возврата выберите «Восстановить»."
        else:
            wizard.require(serving and serving[1] == current, "BROKER_ACK_REQUIRED")
            if action == "preserve":
                detail += "Создать неизменяемый резерв в кластере."
            elif action == "prepare":
                wizard.require(reserved, "BACKUP_REQUIRED")
                output = folder / f"draft-next-r{rev + 1}.json"
                wizard.require(not os.path.lexists(output), "NEW_OUTPUT_REQUIRED")
                detail += (f"Выгрузить {operator.name(current)}.json и сохранить {output.name} с новым ключом. "
                           "В кластере изменений не будет.")
            else:
                wizard.require(reserved, "BACKUP_REQUIRED")
                wizard.require(candidate["revision"] == rev + 1, "NEXT_REVISION_REQUIRED")
                detail += ("Создать или проверить неизменяемый резерв следующей ревизии. "
                           f"Заменить проекцию с сохранением прежних ключей. Новая {status(candidate)}")
        binding = (hashes, namespace, guard["metadata"]["uid"], serving[2] if serving else None,
                   reserved, location(folder), fields["file"] if candidate else None,
                   wizard.checksum(material) if material else None)
        review = Review(action, detail + f"\nКаталог файлов и журнала · {folder}", binding, rev)
        operator.same(snapshot)
        if approved is None:
            return review

        def apply():
            wizard.require(operator.serving() == serving, "KEY_PROJECTION_CHANGED")
            if action == "preserve":
                if reserved:
                    # Подтверждение сверки не разрешает восстановить исчезнувший
                    # Secret или принять новый объект с тем же именем.
                    wizard.require(backup(operator, snapshot) == reserved, "KEY_BACKUP_CHANGED")
                else:
                    operator.backup(serving[0], current, snapshot)
                operator.same(snapshot)
                wizard.require(operator.serving() == serving, "KEY_PROJECTION_CHANGED")
                return f"Резерв проверен. {status(current)}", None
            if action in ("export", "prepare"):
                path = operator.export(folder, expected=snapshot)
                wizard.require(path and operator.canonical(path)[1] == current, "BACKUP_READBACK_FAILED")
                operator.same(snapshot)
                if action == "export":
                    return f"Резерв выгружен. {status(current)}", path
                operator.key(["rotate", "--input-file", path, "--output-file", str(output),
                              "--expected-revision", str(rev)])
                operator.same(snapshot)
                return f"Файл готов. {status(operator.canonical(output)[1])}. Для применения нажмите «Сменить ключ».", str(output)
            return publish(operator, pinned, action, material, candidate, snapshot)

        with wizard.lock_directory(folder):
            return perform(folder, review, approved, apply)


class KeyPanel(Panel):
    def __init__(self, parent, context, kubeconfig):
        super().__init__(parent, "Ключи установки",
                         "Укажите личный каталог 0700. Для ключей черновиков выберите доверенный kubeconfig. "
                         "Начните со сверки состояния. Для SSH Compose нужен только каталог.")
        self.field("directory", "Каталог файлов и журнала", path="directory", readonly=True)
        self.field("context", "Контекст Kubernetes", initial=context)
        self.field("kubeconfig", "Kubeconfig (0600)", path=True, readonly=True, initial=kubeconfig)
        self.field("file", "Файл для сверки или применения", path=True, readonly=True)
        self.actions = {}
        for group in (("state", "preserve", "export"), ("restore", "prepare", "rotate"), ("keygen", "verify")):
            self.actions.update(self.buttons({key: ACTIONS[key] for key in group}, self.start))
        self.buttons({"clear": "Снять выбор файла"}, lambda _: self.values["file"].set(""))
        for value in self.values.values():
            value.trace_add("write", lambda *_: self.status.set("Параметры изменены. Повторите сверку."))

    def start(self, action):
        from tkinter import messagebox
        fields = self.fields()
        execute = signing if action in LOCAL else drafts

        def finish(result):
            message, selected = result
            if selected:
                self.values["file"].set(selected)
            self.status.set(message)

        def confirm(review):
            if not messagebox.askokcancel(ACTIONS[action], review.details, parent=self.window, default="cancel"):
                self.status.set("Действие отменено до записи.")
                return
            self.run(lambda: execute(action, fields, review), finish, FAILED,
                     "Повторная сверка, выполнение и проверка результата…")

        self.run(lambda: execute(action, fields), finish if action in READ else confirm, FAILED,
                 "Проверка прав, файлов и текущего состояния…")
