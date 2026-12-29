"""Доставка полномочий из настольного мастера через семь специализированных исполнителей."""

import json
from pathlib import Path
import re
import uuid

import portable_wizard as wizard
from portable_maintenance import ACTIONS, DocumentPanel
from portable_operation import INVALID, Pending, Review, Scope, invoke, perform, receipt, reconcile, workspace
from portable_release_steps import LIMIT, fingerprint, target

TOOLS = {
    "migration": ("Издатель очистки · миграция роли", "artifact-retention-issuer-migration", "plan apply status"),
    "assets": ("Издатель очистки · объекты и TLS", "artifact-retention-issuer-assets", "plan apply status"),
    "material": ("Издатель очистки · ключ и доступ", "artifact-retention-issuer-material",
                 "plan preflight apply status activate-login"),
    "schema": ("Доставка доверия · схема", "authority-distribute-status-migration", "plan apply observe"),
    "image": ("Доставка доверия · образ издателя", "authority-publisher-image", "nodes plan apply status"),
    "source": ("Доставка доверия · исходники издателя", "authority-rotation-source-delivery",
               "plan apply-migration observe-migration apply-publisher observe-publisher rollback"),
    "sidecar": ("Доставка доверия · потребители", "authority-sidecar-rollout", "plan apply observe rollback"),
}
STEPS = {
    "plan": "Рассчитать план", "apply": "Применить план", "status": "Сверить состояние",
    "nodes": "Проверить образ на узлах", "preflight": "Проверить роль",
    "activate-login": "Включить вход для роли", "observe": "Проверить готовность",
    "apply-migration": "Запустить миграцию", "observe-migration": "Проверить миграцию",
    "apply-publisher": "Переключить издателя", "observe-publisher": "Проверить издателя",
    "rollback": "Вернуть прежнюю конфигурацию",
}
HELP = ("Используйте один личный каталог для плана и всех его шагов. Документы 0600. "
        "После сбоя сначала сверьте состояние по исходному плану.")
TITLES = {
    "plan": "План шага", "target": "Описание цели", "render": "Манифест выпуска",
    "capability": "Возможности издателя", "manifest": "Манифест потребителей", "build": "Сборка образа",
    "node-proof": "Проверка образа на узлах", "publication-plan": "План публикации",
    "publication-evidence": "Журнал публикации", "maintenance-plan": "План обслуживания",
    "maintenance-evidence": "Журнал обслуживания", "traffic-plan": "План остановки трафика",
    "traffic-evidence": "Журнал остановки трафика", "migration-plan": "План миграции",
    "migration-evidence": "Журнал миграции", "projection-plan": "План проекции",
    "projection-evidence": "Журнал проекции",
}
PUBLICATION = ("publication-plan", "publication-evidence")
ADMISSION = ("maintenance-plan", "maintenance-evidence", "traffic-plan", "traffic-evidence")
IMAGE = ("target", "build", *PUBLICATION)
DOCUMENTS = {
    "migration": PUBLICATION, "assets": ("target", *ADMISSION, "migration-plan", "migration-evidence"),
    "material": (), "schema": ("projection-plan", "projection-evidence", *PUBLICATION),
    "image": (*IMAGE, *ADMISSION, "node-proof"), "source": ("render", "capability"), "sidecar": ("manifest",),
}
RISKS = {
    "migration": "Создание Job и миграция роли PostgreSQL. Автоматического отката нет.",
    "assets": "Создание и изменение объектов, сетевых правил и сертификата издателя.",
    "material": "Создание Secret и дополнение набора доверенных ключей.",
    "schema": "Миграция схемы полномочий PostgreSQL. Автоматического отката нет.",
    "image": "Смена образа издателя с перезапуском подов.",
    "source": "Замена источника издателя с перезапуском подов.",
    "sidecar": "Изменение контейнеров полномочий в выбранных службах с перезапуском подов.",
}
CONFIRM = {
    ("schema", "apply"): "APPLY-AUTHORITY-DISTRIBUTE-STATUS",
    ("source", "apply-migration"): "APPLY-STAGING-AUTHORITY-SOURCE-MIGRATION",
    ("source", "apply-publisher"): "APPLY-STAGING-AUTHORITY-PUBLISHER-SOURCE",
    ("source", "rollback"): "ROLLBACK-STAGING-AUTHORITY-PUBLISHER-SOURCE",
    ("sidecar", "apply"): "APPLY-STAGING-AUTHORITY-SIDECARS",
    ("sidecar", "rollback"): "ROLLBACK-STAGING-AUTHORITY-SIDECARS",
}
CHANGES = ("apply", "apply-migration", "apply-publisher", "rollback", "activate-login")
REGISTRIES = ("Из публикации", "Внутренний узел загрузки")
PULL_HOST = "kodex-image-registry-pull.kodex-system.svc.cluster.local"
MATERIAL = {"postgresql-dsn", "postgresql-password", "postgresql-username", "private.jwk", "public.jwk"}


def selection(fields):
    tool = next(key for key, row in TOOLS.items() if row[0] == fields["tool"])
    step = next(key for key, label in STEPS.items() if label == fields["step"])
    return tool, step


def documents(tool, step):
    if step == "nodes":
        return IMAGE
    return DOCUMENTS[tool] if step == "plan" else ("plan",)


def options(tool, step):
    if tool == "material" and step in ("plan", "apply", "activate-login"):
        return ("material",)
    if tool == "image" and step in ("plan", "nodes"):
        return ("source", "revision", "registry")
    if tool == "image" and step == "status":
        return ("executor",)
    if tool == "sidecar" and step in CHANGES:
        return ("status-job",)
    if step == "plan" and tool in ("assets", "source"):
        return ("source", "revision")
    return ()


def checksum(path):
    wizard.require(path.resolve() == path, INVALID)
    return wizard.checksum(wizard.read_file(path, LIMIT, private=True))


def inputs(tool, step, fields):
    files, pins = {}, {}
    for key in documents(tool, step):
        path = wizard.path_of(fields[key])
        pins[key] = checksum(path)
        files[key] = str(path)
    wizard.require(len(set(files.values())) == len(files), INVALID)
    for key in options(tool, step):
        value = fields[key]
        if key == "material":
            # Секреты читает только штатный исполнитель. Проверяем владение и смену файлов до запуска.
            directory = workspace(value)
            wizard.require({p.name for p in directory.iterdir()} == MATERIAL, INVALID)
            for name in MATERIAL:
                path = directory / name
                meta = path.lstat()
                wizard.require(path.is_file() and not path.is_symlink() and meta.st_nlink == 1 and
                               meta.st_uid == directory.stat().st_uid and meta.st_mode & 0o777 == 0o600, INVALID)
                pins[name] = (meta.st_dev, meta.st_ino, meta.st_ctime_ns, meta.st_size)
        elif key == "source":
            path = wizard.path_of(value)
            wizard.require(path.resolve() == path and path.is_dir(), INVALID)
        elif key == "registry":
            wizard.require(value in REGISTRIES, INVALID)
            if value == REGISTRIES[0]:
                continue
            key, value = "pull-registry", PULL_HOST
        elif key == "status-job":
            wizard.require(re.fullmatch("authority-freshness-[a-z0-9][a-z0-9-]{0,40}[a-z0-9]", value), INVALID)
        else:
            if key == "executor" and not value:
                continue
            wizard.require(re.fullmatch("[a-f0-9]{40}", value), INVALID)
            if key == "executor":
                key = "predecessor-executor-sha"
            elif tool == "assets":
                key = "source-sha"
        files[key] = value
    return files, pins


def evidence(plan, tool, step):
    if tool == "source" or tool == "sidecar":
        suffix = step.replace("observe-", "apply-")
        return plan.with_suffix("." + suffix + ".jsonl")
    return plan.with_suffix(".jsonl")


def arguments(tool, step, fields, files, plan, sha, cluster, namespace):
    wizard.require(step in TOOLS[tool][2].split(), INVALID)
    flags = {"context": fields["context"]}
    if tool not in ("source", "sidecar"):
        flags["kubeconfig"] = fields["kubeconfig"]
    flags.update(files)
    if step in ("plan", "nodes"):
        name = "plan" if step == "plan" and tool in ("schema", "image") else "output"
        flags[name] = str(plan)
        if tool in ("material", "migration"):
            flags.update({"cluster-uid": cluster, "namespace-uid": namespace})
    elif tool == "source":
        flags["migration-receipt"] = str(plan.with_suffix(".migration.json"))
    if (step == "plan" and tool in ("migration", "assets") or step in CHANGES or
            step in ("status", "observe") and tool != "sidecar"):
        flags["evidence"] = str(evidence(plan, tool, step))
    if step in CHANGES:
        if (tool, step) in CONFIRM:
            flags["confirm"] = CONFIRM[tool, step]
        else:
            flags["approved-plan-sha"] = sha
    argv = ["node", str(wizard.ROOT / "tools/release" / (TOOLS[tool][1] + ".mjs")), step]
    for key, value in flags.items():
        argv.extend(("--" + key, value))
    return argv


def load_plan(path):
    value = json.loads(wizard.read_file(path, LIMIT, private=True), object_pairs_hook=wizard.unique_fields)
    wizard.require(isinstance(value, dict) and value, INVALID)
    return value


def plan_summary(tool, plan):
    lines = []
    if tool == "sidecar":
        names = [entry["name"] for entry in plan["targets"]]
        wizard.require(1 <= len(names) <= 2 and
                       all(re.fullmatch(r"[a-z0-9][a-z0-9-]{0,62}", name) for name in names), INVALID)
        lines.append("Службы · " + ", ".join(names))
    if tool == "assets":
        lines.append("Объектов · " + str(len(plan["steps"])))
    source = plan.get("source", {})
    revision = plan.get("sourceRevision") or plan.get("revision") or plan.get("capability", {}).get("revision")
    if isinstance(source, dict):
        revision = revision or source.get("sourceSHA") or source.get("revision")
    if revision:
        wizard.require(re.fullmatch("[a-f0-9]{40}", revision), INVALID)
        lines.append("Исходники · " + revision)
    image = source["imageRef"] if tool == "image" else plan.get("image")
    if isinstance(image, str):
        wizard.require(re.fullmatch(r"[a-z0-9.:/-]+@sha256:[a-f0-9]{64}", image), INVALID)
        lines.append("Образ · " + image)
    return lines


def generated(tool, step, path, raw, binding):
    plan = load_plan(path)
    sha = fingerprint(plan)
    if step == "nodes":
        value = json.loads(raw, object_pairs_hook=wizard.unique_fields)
        wizard.require(value["status"] == "READBACK" and plan["sourceSHA"] == value["sourceSHA"] and
                       plan["imageRef"] == value["imageRef"] and plan["nodes"], INVALID)
        return f"Образ подтверждён на узлах · {len(plan['nodes'])}\nФайл · {path.name}"
    if tool in ("source", "sidecar"):
        label = "source delivery" if tool == "source" else "sidecar"
        wizard.require(raw.decode().strip() == f"Authority {label} plan: {sha}", INVALID)
    else:
        value = json.loads(raw, object_pairs_hook=wizard.unique_fields)
        wizard.require(value["status"] == ("PLAN_ONLY" if tool == "image" else "PLANNED") and
                       value["planSHA256"] == sha, INVALID)
    details = plan_summary(tool, plan)
    wizard.write_json(path.with_suffix(".binding.json"), dict(binding, sha=sha))
    return "\n".join([f"План · {path.name}", "SHA-256 · " + sha, *details])


def outcome(tool, step, plan, value):
    """Точное наблюдение разрешает только подтверждённый переход исходной попытки."""
    if tool == "sidecar":
        rows = value["targets"]
        wizard.require(value["intent"] == plan["intent"] and
                       [row["name"] for row in rows] == [entry["name"] for entry in plan["targets"]] and
                       rows and all(row["spec"] in ("BEFORE", "AFTER") for row in rows), INVALID)
        if step != "observe":
            wizard.require(value["status"] == "APPLIED", INVALID)
            return Pending("Изменения приняты. Проверьте готовность и исполняемые файлы."), {}
        if all(row["ready"] is True and row["spec"] == "AFTER" for row in rows):
            return "Потребители и их исполняемые файлы проверены.", {"apply": "VERIFIED"}
        if all(row["ready"] is True and row["spec"] == "BEFORE" for row in rows):
            return "Подтверждена исходная конфигурация.", {"rollback": "VERIFIED"}
        return Pending("Переход не завершён. Повторите проверку готовности."), {}
    if tool == "image":
        wizard.require(value["type"] == "OBSERVED" and value["deploymentUID"] == plan["deploymentUID"], INVALID)
        state = value["state"]
        if state == "BEFORE" and step == "status":
            return "Подтверждён прежний образ.", {"apply": "NOT_APPLIED"}
        if state == "CONVERGING":
            return Pending("Идёт смена образа. Повторите сверку."), {}
        wizard.require(state == "READY", INVALID)
        return "Издатель готов на новом образе.", {"apply": "VERIFIED"}
    state = value["status"]
    if tool == "material":
        wizard.require(value["planSHA256"] == fingerprint(plan), INVALID)
        if step == "preflight":
            wizard.require(state == "ISSUER_ROLE_READY", INVALID)
            return "Роль издателя проверена.", {}
        if step == "status" and state == "LOGIN_RECONCILIATION_REQUIRED":
            return Pending("Исход включения входа неизвестен. Повтор запрещён. Требуется сверка у владельца базы."), {}
        if step == "status" and state == "MATERIAL_PENDING":
            return Pending("Часть объектов ожидает доставки. Заново подтвердите применение исходного плана."), {
                "apply": "RESUMABLE"}
        if state == "MATERIAL_STAGED" and step in ("apply", "status"):
            return "Материал доставлен. Включение входа проверяется отдельно.", {"apply": "VERIFIED"}
        wizard.require(step in ("status", "activate-login") and state == "LOGIN_INITIALIZED", INVALID)
        return "Вход издателя подтверждён.", {"apply": "VERIFIED", "activate-login": "VERIFIED"}
    if tool == "assets" and step == "status" and state == "NOT_STARTED":
        return Pending("Остались неподтверждённые объекты. Проверьте план перед продолжением."), {"apply": "RESUMABLE"}
    if step.endswith("-migration") or tool in ("schema", "migration"):
        if state == "RUNNING":
            return Pending("Миграция выполняется. Дождитесь завершения и сверьте состояние."), {}
        if tool == "source":
            wizard.require(state == "SUCCEEDED", INVALID)
            return "Миграция завершена.", {"apply-migration": "VERIFIED"}
        wizard.require(state == "PASS" and re.fullmatch("[0-9]{14}", str(value["migrationVersion"])), INVALID)
        return "Подтверждена версия схемы · " + str(value["migrationVersion"]), {"apply": "VERIFIED"}
    if tool == "source":
        wizard.require(value["intentID"] == plan["intentID"], INVALID)
        if step == "rollback":
            wizard.require(state == "ROLLED_BACK", INVALID)
            return "Возврат издателя подтверждён.", {}
        wizard.require(state == "PASS" and value["revision"] == plan["revision"], INVALID)
        return "Новая версия издателя подтверждена.", {"apply-publisher": "VERIFIED"}
    wizard.require(tool == "assets" and state == "PASS" and value["planSHA256"] == fingerprint(plan), INVALID)
    return "Объекты и сертификат проверены.", {"apply": "VERIFIED"}


def execute(action, fields, approved=None):
    wizard.require(action in ACTIONS, INVALID)
    tool, step = selection(fields)
    wizard.require(step in TOOLS[tool][2].split(), INVALID)
    folder = workspace(fields["directory"])
    files, pins = inputs(tool, step, fields)
    creating = step in ("plan", "nodes")
    stem = "trust-" + tool + "-"
    if creating:
        name = approved.binding[-1] if approved else stem + uuid.uuid4().hex + ".json"
        path = folder / name
        wizard.require(not path.exists() and not path.is_symlink(), INVALID)
    else:
        path = Path(files["plan"])
        name = path.name
    wizard.require(path.parent == folder and re.fullmatch(stem + r"[a-f0-9]{32}\.json", name), INVALID)
    plan = {} if creating else load_plan(path)
    sha = "" if creating else fingerprint(plan)
    with target(fields) as (pinned, identity):
        cluster = identity[1]
        namespace = wizard.namespace_uid(pinned, "kodex-system")
        wizard.require(namespace, INVALID)
        binding = dict(tool=tool, name=name, context=pinned["context"], cluster=cluster, namespace=namespace)
        if not creating:
            wizard.require(wizard.read_json(path.with_suffix(".binding.json")) == dict(binding, sha=sha), INVALID)

        def scope(operation):
            return Scope(stem + operation, cluster, sha or step)

        if action == "receipt":
            return receipt(folder, scope(step), STEPS)
        command = arguments(tool, step, fields, files, path, sha, cluster, namespace)
        journal = evidence(path, tool, step)
        watched = [journal]
        if tool == "source":
            watched.append(path.with_suffix(".migration.json"))

        def snapshot():
            return [checksum(file) if file.exists() or file.is_symlink() else None for file in watched]

        previous = snapshot()
        summary = [fields["tool"] + " · " + fields["step"], f"{pinned['context']} · {cluster}",
                   "kodex-system · " + namespace, "Исполнитель · " + identity[2], "Файл · " + name]
        if plan:
            summary += ["SHA-256 плана · " + sha, *plan_summary(tool, plan)]
        if "revision" in options(tool, step):
            summary.append("Исходники · " + fields["revision"])
        if step in CHANGES:
            summary.append("Журнал · " + journal.name)
            summary.append({"apply-migration": RISKS["schema"], "activate-login": "Установка пароля роли PostgreSQL.",
                            "rollback": "Возврат конфигурации с перезапуском подов. Схема базы не меняется."}
                           .get(step, RISKS[tool]))
        review = Review(step, "\n".join(summary), (identity, command, pins, previous, folder.stat().st_ino, name))
        if action == "review":
            return review

        def verify_connection():
            with wizard.sealed_connection(fields) as (_, hashes):
                wizard.require(hashes == identity[0], INVALID)

        def validate():
            verify_connection()
            wizard.require(wizard.namespace_uid(pinned, "kube-system") == cluster and
                           wizard.namespace_uid(pinned, "kodex-system") == namespace and
                           inputs(tool, step, fields) == (files, pins) and snapshot() == previous, INVALID)

        def run():
            raw = invoke(command, 1800, keep=4 << 20, kubeconfig=pinned["kubeconfig"],
                         connection_binding=identity[0] if tool not in ("source", "sidecar") else None)
            verify_connection()
            if creating:
                return generated(tool, step, path, raw, binding)
            wizard.require(checksum(path) == pins["plan"], INVALID)
            value = json.loads(raw, object_pairs_hook=wizard.unique_fields)
            message, resolutions = outcome(tool, step, plan, value)
            if step not in CHANGES:
                for operation, state in resolutions.items():
                    reconcile(folder, scope(operation), operation, state, value, evidence=evidence(path, tool, operation))
            return message

        if step in CHANGES:
            return perform(folder, scope(step), review, approved, run, evidence=journal, validate=validate)
        wizard.require(review == approved, INVALID)
        with wizard.lock_directory(folder):
            validate()
            return run()


class TrustDeliveryPanel(DocumentPanel):
    def __init__(self, parent, context, kubeconfig):
        super().__init__(parent, "Доставка доверия и издатель очистки", HELP)
        self.field("tool", "Операция", options=[row[0] for row in TOOLS.values()])
        self.steps = self.field("step", "Шаг", options=list(STEPS.values()))
        self.field("directory", "Личный каталог (0700)", path="directory", readonly=True)
        self.field("context", "Контекст", initial=context)
        self.field("kubeconfig", "Kubeconfig (0600)", path=True, readonly=True, initial=kubeconfig)
        start = self.page.grid_size()[1]
        self.field("material", "Подготовленные ключи (0700)", path="directory", readonly=True)
        self.field("source", "Каталог исходников", path="directory", readonly=True)
        self.field("revision", "Коммит исходников")
        self.field("registry", "Реестр", options=REGISTRIES)
        self.field("executor", "Прежний коммит (если нужен)")
        self.field("status-job", "Имя задания проверки свежести")
        self.rows = {widget: tuple(self.values)[widget.grid_info()["row"] - start + 5]
                     for widget in self.page.winfo_children() if widget.grid_info()["row"] >= start}
        self.document_list()
        self.bind(ACTIONS, execute, HELP)

    def invalidate(self, *_):
        tool, step = selection(self.fields())
        steps = TOOLS[tool][2].split()
        self.steps.configure(values=[STEPS[key] for key in steps])
        if step not in steps:
            self.steps.current(0)
            step = steps[0]
        for widget, key in self.rows.items():
            if key in options(tool, step):
                widget.grid()
            else:
                widget.grid_remove()
        self.show_documents(documents(tool, step), (), TITLES)
        super().invalidate()
