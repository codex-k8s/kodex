"""Адресная публикация образов, доставка Telegram и переход зависимостей интерфейса."""

import base64
import json
import os
from pathlib import Path
import re
import uuid

import portable_wizard as wizard
from portable_maintenance import ACTIONS, DocumentPanel
from portable_operation import INVALID, Pending, Review, Scope, invoke, perform, receipt, reconcile, workspace
from portable_release_steps import fingerprint, target

TOOLS = {
    "frontend": ("Зависимости интерфейса", "frontend-dependency-transition", "plan rollback-plan apply observe"),
    "registry": ("Публикация образа в реестре", "stable-image-publication", "plan retained-plan apply readback"),
    "components": ("Проверка образов компонентов", "component-publication", "prepare qualify readback"),
    "telegram": ("Telegram · объекты без запуска", "telegram-resource-create", "plan apply status"),
    "egress": ("Telegram · образ исходящего доступа", "telegram-egress-revision-candidate", "plan qualify readback"),
    "port": ("Telegram · исправление порта", "telegram-port-repair", "plan"),
}
STEPS = {"plan": "Рассчитать план", "rollback-plan": "Рассчитать план возврата", "apply": "Применить план",
         "observe": "Сверить развёртывание", "readback": "Сверить результат", "status": "Сверить объекты",
         "retained-plan": "Рассчитать план для сохранённого образа", "prepare": "Подготовить публикацию",
         "qualify": "Проверить загрузку на узлах"}
FILES = {"plan": "План шага", "configuration": "Описание набора компонентов", "receipt": "Квитанция сборки",
         "prepared": "Подготовленная публикация", "archive": "Архив OCI", "target": "Описание цели",
         "publication": "Публикация interaction-gateway", "candidate": "Кандидат исходящего доступа",
         "migration-plan": "План миграции", "migration-evidence": "Журнал миграции"}
INPUTS = {("frontend", "plan"): (), ("registry", "plan"): ("receipt", "archive"),
          ("registry", "retained-plan"): ("archive",), ("components", "prepare"): ("configuration",),
          ("telegram", "plan"): ("target", "publication"), ("egress", "plan"): ("candidate", "migration-plan"),
          ("port", "plan"): ("migration-plan", "migration-evidence")}
TEXT = {("frontend", "plan"): ("source", "revision", "cache"),
        ("registry", "plan"): ("tool-state-directory",), ("registry", "retained-plan"): ("component", "tool-state-directory")}
HINT = ("Выберите шаг, укажите личный каталог и файлы 0600. При потере ответа выберите сверку с тем же планом. "
        "Для Telegram шаг создания оставляет службы выключенными. Публикация образа не запускает развёртывание.")
CHANGE = {"frontend": "Будут заменены исходники и кэш, затем перезапущен интерфейс.",
          "registry": "Будет выполнена запись образа в реестр. Подтвердите разрешение издателя.",
          "components": "Образы будут загружены на узлы без развёртывания.",
          "egress": "Образ исходящего доступа будет загружен на узлы без развёртывания.",
          "telegram": "Создаются отсутствующие объекты без активации. Число реплик останется нулевым."}
LIMIT = 16 << 20


def parse(fields):
    tool = next(key for key, row in TOOLS.items() if row[0] == fields["tool"])
    step = next(key for key, label in STEPS.items() if label == fields["step"])
    wizard.require(step in TOOLS[tool][2].split(), INVALID)
    return tool, step


def inputs(tool, step):
    default = {"components": ("prepared",), "telegram": ("plan", "publication")}.get(tool, ("plan",))
    return INPUTS.get((tool, step), default)


def document(path):
    return json.loads(wizard.read_file(path, LIMIT, private=True), object_pairs_hook=wizard.unique_fields)


def load(tool, step, fields):
    files, pins = {}, {}
    for key in inputs(tool, step):
        path = wizard.path_of(fields[key])
        wizard.require(path.resolve(strict=True) == path and path.is_file(), INVALID)
        files[key] = str(path)
        if key == "archive":
            stat = path.stat()
            wizard.require(stat.st_uid == os.getuid() and stat.st_nlink == 1 and not stat.st_mode & 0o077, INVALID)
            pins[key] = (stat.st_dev, stat.st_ino, stat.st_size, stat.st_ctime_ns)
        else:
            pins[key] = wizard.checksum(wizard.read_file(path, LIMIT, private=True))
    for key in TEXT.get((tool, step), ()):
        value = fields[key]
        if key in ("component", "revision"):
            wizard.require(re.fullmatch(r"[a-z0-9][a-z0-9-]{0,62}" if key == "component" else r"[a-f0-9]{40}", value), INVALID)
        else:
            path = wizard.path_of(value)
            wizard.require(path.is_dir() and path.resolve() == path, INVALID)
        files[key] = value
    return files, pins


def safe(value):
    wizard.require(isinstance(value, str) and re.fullmatch(r"[a-zA-Z0-9._:/@+-]{1,400}", value), INVALID)
    return value


def plan_summary(tool, plan, context, cluster, namespace):
    if tool == "frontend":
        data = plan["target"]
        wizard.require(plan["kind"] == "FRONTEND_DEPENDENCIES" and plan["context"] == context
                       and plan["namespaceUID"] == namespace and data["name"] == "staff-control-center"
                       and wizard.UID.fullmatch(data["uid"]) and re.fullmatch("[a-f0-9]{40}", data["source"]["revision"]), INVALID)
        return f"staff-control-center · {data['uid']} · ревизия {data['source']['revision']} · кэш {safe(data['cache']['identity'])}"
    scope = plan["configuration"] if tool == "components" else plan["target"] if tool in ("telegram", "egress") else plan
    wizard.require(scope["context"] == context and scope["clusterUID"] == cluster and scope["namespaceUID"] == namespace, INVALID)
    if tool == "registry":
        return safe(plan["image"]["component"]) + " · " + safe(plan["image"]["digest"])
    if tool == "egress":
        return safe(plan["source"]["imageRef"]) + f" · узлов {len(scope['nodes'])}"
    if tool == "components":
        parts = plan["publication"]["components"]
        wizard.require(parts and all(wizard.HEX.fullmatch(p["componentLockSHA256"]) for p in parts), INVALID)
        for part in parts:
            lock = base64.b64decode(part["componentLockRawBase64"], validate=True)
            wizard.require(wizard.checksum(lock) == part["componentLockSHA256"], INVALID)
        return "Образы · " + ", ".join(safe(p["component"]) for p in parts) + f". Узлов {len(scope['nodes'])}."
    wizard.require(tool == "telegram" and wizard.UID.fullmatch(plan["createID"]) and plan["objects"], INVALID)
    names = [safe(p["request"]["kind"]) + "/" + safe(p["request"]["metadata"]["name"]) for p in plan["objects"]]
    return " · ".join(names)


def arguments(tool, step, files, context, kube, output, plan, journal):
    options = dict(files)
    if step != "prepare":
        options["context"] = context
        if tool != "frontend":
            options["kubeconfig"] = kube
    if tool == "telegram":
        options.update(evidence=str(journal))
        if step == "plan":
            options.update(plan=str(output))
    elif tool == "frontend" and step in ("observe", "apply"):
        options.update(evidence=str(journal))
        if step == "apply":
            options["confirm"] = "APPLY-STAGING-FRONTEND-DEPENDENCIES"
    else:
        options["output"] = str(output)
    if step in ("apply", "qualify") and tool != "frontend":
        options["approved-plan-sha"] = fingerprint(plan)
    return ["node", str(wizard.ROOT / "tools/release" / (TOOLS[tool][1] + ".mjs")), step,
            *(arg for key, value in options.items() for arg in ("--" + key, value))]


def outcome(tool, step, data, plan, output):
    if step in ("plan", "rollback-plan", "retained-plan", "prepare"):
        path = output / "plan.json" if tool == "registry" else output
        result = document(path)
        expected = {"telegram": data.get("qualification") == "PLAN_ONLY_NOT_APPLIED",
                    "registry": data.get("status") == "PASS" and data.get("phase") == "PLAN_ONLY",
                    "components": data.get("status") == "PASS" and data.get("phase") == "PREPARED_NOT_NODE_QUALIFIED",
                    "frontend": data.get("status") == "PLANNED"}.get(tool, data.get("status") == "PLAN_ONLY")
        wizard.require(expected and data["repairSHA256" if tool == "port" else "planSHA256"] == fingerprint(result), INVALID)
        note = "Для применения выберите исправление в «Миграции и остановка служб»." if tool == "port" else "Изменения не применялись."
        return f"План подготовлен · {path.parent.name + '/' if tool == 'registry' else ''}{path.name}\n{note}", ""
    if tool == "frontend":
        if data["status"] == "UNKNOWN":
            return Pending("Исход обновления неизвестен. Сверьте развёртывание по исходному плану."), ""
        selected = plan["target"]
        wizard.require(data["status"] == "PASS" and data["releaseID"] == selected["releaseID"]
                       and data["revision"] == selected["source"]["revision"] and data["cacheIdentity"] == selected["cache"]["identity"], INVALID)
        return "Развёртывание интерфейса и версия кэша подтверждены.", "VERIFIED"
    if tool == "registry":
        wizard.require(data["status"] == "PASS" and data["phase"] == "REGISTRY_PUBLICATION_ONLY"
                       and data["digest"] == plan["image"]["digest"] and data["component"] == plan["image"]["component"]
                       and data["nodePull"] == "NOT_RUN", INVALID)
        return f"Образ подтверждён в реестре. Загрузка узлами не проверялась. Журнал · {output.name}", "VERIFIED"
    if tool == "telegram":
        rows = data["resources"]
        names = [f"{r['apiVersion']}|{r['kind']}|{r['metadata']['name']}" for r in (item["request"] for item in plan["objects"])]
        wizard.require(data["schema"] == "kodex.telegram-resource-create-readback/v1" and data["planSHA256"] == fingerprint(plan)
                       and data["qualification"] == "NOT_ACTIVATED_NOT_INSTALLED" and [row["resource"] for row in rows] == names
                       and all(row["state"] == "ABSENT" or row["state"] == "CREATED_DORMANT" and wizard.UID.fullmatch(row["uid"])
                               for row in rows), INVALID)
        missing = sum(row["state"] == "ABSENT" for row in rows)
        wizard.require(data["state"] == ("INCOMPLETE" if missing else "CREATED_DORMANT"), INVALID)
        if missing:
            return Pending(f"Отсутствуют {missing} из {len(rows)} объектов. Для продолжения подтвердите прежний план."), "RESUMABLE"
        return f"Сверено объектов {len(rows)}. Службы Telegram не активированы.", "VERIFIED"
    result = document(output)
    if tool == "components":
        wizard.require(data["status"] == "PASS" and data["phase"] == "NODE_QUALIFIED_NOT_DEPLOYED"
                       and data["publicationSHA256"] == fingerprint(result), INVALID)
    else:
        wizard.require(data["status"] == "NODE_QUALIFIED_NOT_DEPLOYED" and data["candidateSHA256"] == fingerprint(result)
                       and data["imageRef"] == plan["source"]["imageRef"], INVALID)
    return f"Образ проверен на узлах. Службы не развёртывались. Файл · {output.name}", "VERIFIED"


def execute(action, fields, approved=None):
    wizard.require(action in ACTIONS, INVALID)
    tool, step = parse(fields)
    folder = workspace(fields["directory"])
    files, pins = load(tool, step, fields)
    plan_path = files.get("plan") or files.get("prepared")
    plan = document(Path(plan_path)) if plan_path else None
    with target(fields) as (pinned, identity):
        context = pinned["context"]
        namespace = wizard.namespace_uid(pinned, "kodex-system")
        wizard.require(namespace and wizard.UID.fullmatch(namespace), INVALID)
        base = "change-" + tool + "-"
        token = approved.binding[-1] if approved else uuid.uuid4().hex
        wizard.require(re.fullmatch("[a-f0-9]{32}", token), INVALID)
        output = folder / (base + token + ("" if tool == "registry" and not plan else ".json"))
        journal = None
        if tool == "telegram" or tool == "frontend" and step in ("apply", "observe"):
            journal = Path((plan_path or str(output)) + ".evidence")
            wizard.require(journal.parent == folder and not journal.is_symlink(), INVALID)
            if plan and tool == "telegram":
                wizard.require(plan["planPath"] == plan_path and plan["evidencePath"] == str(journal), INVALID)
        changed = step in ("apply", "qualify")
        target_step = "qualify" if tool in ("components", "egress") else "apply"
        scope = Scope(base + target_step, identity[1], fingerprint(plan)) if plan else None
        if action == "receipt":
            return receipt(folder, scope, STEPS) if scope else "Для подготовительного шага используется файл результата."
        summary = [fields["tool"] + " · " + fields["step"], f"{context} · {identity[1]}"]
        if plan:
            summary += [plan_summary(tool, plan, context, identity[1], namespace), "SHA-256 · " + fingerprint(plan)]
        if changed:
            summary.append(CHANGE[tool])
        if not journal or not plan:
            summary.append("Результат · " + output.name)
        review = Review(step, "\n".join(summary), (identity, namespace, tool, files, pins, folder.stat().st_ino, token))
        if action == "review":
            return review
        kube = wizard.path_of(fields["kubeconfig"])
        wizard.require(kube.resolve(strict=True) == kube, INVALID)

        def validate():
            wizard.require(wizard.namespace_uid(pinned, "kube-system") == identity[1] and
                           wizard.namespace_uid(pinned, "kodex-system") == namespace and load(tool, step, fields) == (files, pins)
                           and wizard.checksum(wizard.read_file(kube, wizard.KUBECONFIG_SIZE_LIMIT, private=True)) == identity[0]["kubeconfigSHA256"], INVALID)

        def run():
            # Миграционный план Telegram закрепляет абсолютный путь к исходному kubeconfig.
            bound = tool in ("port", "egress")
            config = str(kube) if bound else pinned["kubeconfig"]
            cmd = arguments(tool, step, files, context, config, output, plan, journal)
            raw = invoke(cmd, 900, keep=4 << 20, kubeconfig=pinned["kubeconfig"],
                         connection_binding=identity[0] if bound else None,
                         accept_status={2: ("UNKNOWN",)} if tool == "frontend" else None)
            data = json.loads(raw, object_pairs_hook=wizard.unique_fields)
            message, state = outcome(tool, step, data, plan, output)
            if scope and step in ("status", "observe", "readback") and state:
                validate()
                reconcile(folder, scope, target_step, state, data, evidence=journal)
            return message

        if changed:
            return perform(folder, scope, review, approved, run, evidence=journal, validate=validate)
        wizard.require(review == approved, INVALID)
        with wizard.lock_directory(folder):
            validate()
            return run()


class ChangeDeliveryPanel(DocumentPanel):
    def __init__(self, parent, context, kubeconfig):
        super().__init__(parent, "Интерфейс, Telegram и образы", HINT)
        self.field("tool", "Операция", options=[row[0] for row in TOOLS.values()])
        self.steps = self.field("step", "Шаг", options=list(STEPS.values()))
        self.field("context", "Контекст", initial=context)
        self.field("kubeconfig", "Kubeconfig", path=True, readonly=True, initial=kubeconfig)
        self.field("directory", "Планы и журнал (0700)", path="directory", readonly=True)
        self.rows = {}
        for key, label in (("source", "Исходники"), ("revision", "SHA коммита"), ("cache", "Кэш зависимостей"),
                           ("tool-state-directory", "Каталог инструментов"), ("component", "Компонент")):
            row = self.page.grid_size()[1]
            self.field(key, label, path="directory" if key not in ("revision", "component") else False)
            self.rows[key] = self.page.grid_slaves(row=row)
        self.document_list()
        self.bind(ACTIONS, execute, HINT)

    def invalidate(self, *_):
        tool = next(key for key, row in TOOLS.items() if row[0] == self.values["tool"].get())
        options = [STEPS[s] for s in TOOLS[tool][2].split()]
        self.steps.configure(values=options)
        if self.values["step"].get() not in options:
            self.steps.current(0)
        _, step = parse(self.fields())
        for key, widgets in self.rows.items():
            for widget in widgets:
                widget.grid() if key in TEXT.get((tool, step), ()) else widget.grid_remove()
        self.show_documents(inputs(tool, step), (), FILES)
        super().invalidate()
