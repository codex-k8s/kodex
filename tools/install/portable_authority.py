"""Специализированные операции проверки и восстановления доверия на стенде."""

import json
from pathlib import Path
import re
import tempfile
import uuid

import portable_wizard as wizard
from portable_operation import Scope, reconcile, OperationPanel, Review, Pending, invoke, perform, receipt, workspace, INVALID
from portable_release_steps import target, fingerprint, LIMIT

# Включение, чтение состояния и восстановление используют разные, закрытые параметры задания.
TOOLS = {
    "freshness-status": ("Версия и срок актуальности", "freshness-transition", "source revision", "plan apply observe"),
    "freshness-watch": ("Наблюдать 45 секунд", "freshness-transition", "source revision", "plan apply observe"),
    "freshness-activate": ("Включить проверку актуальности", "freshness-transition",
                           "source revision capability admission promotion", "plan apply observe"),
    "status": ("Состояние ротации", "rotation-transition", "source revision source-delivery-plan source-migration-receipt",
               "plan apply observe resume"),
    "abort": ("Прервать подготовленную ротацию", "rotation-transition",
              "source revision source-delivery-plan source-migration-receipt intent-id source-revision source-digest-sha256",
              "plan apply observe resume"),
    "rotation-watch": ("Сверить ротацию по номеру операции", "rotation-transition", "", "observe"),
    "watcher": ("Снять доказательство исполнения задания", "freshness-job-proof-watcher", "job capability",
                "plan watch resume"),
    "repair": ("Восстановить происхождение ревизии", "legacy-provenance-repair",
               "source revision rotation-plan source-plan migration-receipt proof", "plan apply observe"),
    "readers": ("Восстановить чтение полномочий", "reader-recovery", "manifest capability rotation-plan",
                "plan apply observe"),
    "outage": ("Проверить потерю связи на 40 секунд", "freshness-outage", "pod mode", "plan apply observe restore"),
}
MODES = {"plan": "Собрать план", "apply": "Применить план", "observe": "Сверить состояние",
         "watch": "Начать наблюдение", "resume": "Продолжить прерванный шаг", "restore": "Вернуть сетевые правила"}
ACTIONS = {"review": "Проверить шаг", "apply": "Выполнить шаг…", "receipt": "Журнал шага"}
FILES = {"plan": "План шага", "capability": "Проверенные программы", "admission": "Доказательство допуска",
         "promotion": "Доказательство продвижения", "source-delivery-plan": "План поставки¹",
         "source-migration-receipt": "Квитанция миграции¹", "rotation-plan": "План ротации",
         "source-plan": "План поставки", "migration-receipt": "Квитанция миграции", "proof": "Доказательство",
         "manifest": "Манифест восстановления", "evidence": "Журнал применения"}
TEXT = {"source": "Каталог исходников", "revision": "Коммит исходников", "job": "Имя задания",
        "intent-id": "UUID намерения", "source-revision": "Номер исходной ревизии",
        "source-digest-sha256": "SHA-256 источника", "operation-id": "UUID операции", "pod": "Имя Pod"}
DESTINATIONS = {"Служба сверки": "attestor", "База данных": "database"}
CONFIRM = {"freshness-transition": "APPLY-STAGING-AUTHORITY-FRESHNESS",
           "rotation-transition": "APPLY-STAGING-AUTHORITY-ROTATION",
           "legacy-provenance-repair": "REPAIR-STAGING-LEGACY-PROVENANCE",
           "reader-recovery": "RECOVER-STAGING-AUTHORITY-READERS",
           "freshness-outage": "APPLY-STAGING-AUTHORITY-OUTAGE"}
K3S = ("repair", "readers")
SOURCE_PAIR = ("source-delivery-plan", "source-migration-receipt")
INTRO = ("Только испытательный стенд. Даже чтение через новое задание требует подтверждения. "
         "¹ Для установки из исходников нужны оба файла. Для готового образа оставьте их пустыми.")
NAMESPACE = "kodex-system"


def fields_for(tool, mode):
    wizard.require(tool in TOOLS and mode in TOOLS[tool][3].split(), INVALID)
    if mode == "plan":
        return TOOLS[tool][2].split()
    if tool == "rotation-watch":
        return ["plan", "operation-id"]
    if mode == "resume" or tool in K3S and mode == "observe":
        return ["plan", "evidence"]
    return ["plan"]


def text_value(key, value):
    if key == "source":
        path = wizard.path_of(value)
        wizard.require(path.resolve() == path and path.is_dir(), INVALID)
    elif key in ("intent-id", "operation-id"):
        wizard.require(wizard.UID.fullmatch(value), INVALID)
    elif key == "source-revision":
        wizard.require(re.fullmatch(r"[1-9][0-9]{0,15}", value) and int(value) <= 9007199254740991, INVALID)
    elif key == "source-digest-sha256":
        wizard.require(wizard.HEX.fullmatch(value), INVALID)
    elif key == "revision":
        wizard.require(re.fullmatch("[a-f0-9]{40}", value), INVALID)
    elif key == "mode":
        return DESTINATIONS[value]
    else:
        wizard.require(re.fullmatch("[a-z][a-z0-9.-]{0,252}", value), INVALID)
    return value


def check_plan(tool, plan, context, params):
    wizard.require(plan.get("context", context if tool == "readers" else "") == context, INVALID)
    if tool.startswith("freshness-") or tool in ("status", "abort"):
        wizard.require(plan["action"] == tool and "policyTransition" not in plan, INVALID)
    elif tool == "rotation-watch":
        wizard.require(plan["action"] == "rotate" and plan["ownerOperationID"] == params["operation-id"] and
                       "policyTransition" not in plan, INVALID)
    elif tool == "outage":
        wizard.require(plan.get("mode") in DESTINATIONS.values() and plan["changes"], INVALID)
    elif tool == "watcher":
        wizard.require(plan["boundary"]["job"]["name"] and plan["k3sSudo"] is False, INVALID)
    elif tool in K3S:
        wizard.require(plan["kind"] == ("LEGACY_PROVENANCE_REPAIR" if tool == "repair"
                                       else "AUTHORITY_READER_RECOVERY"), INVALID)


def inputs(tool, mode, fields):
    params, data, details = {}, {}, []
    for key in fields_for(tool, mode):
        value = fields[key]
        if key in FILES:
            if key in SOURCE_PAIR and not value:
                continue
            path = wizard.path_of(value)
            wizard.require(path.resolve() == path, INVALID)
            data[key] = wizard.read_file(path, LIMIT, private=True)
        else:
            value = text_value(key, value)
            details.append(value)
        params[key] = value
    wizard.require(all(k in params for k in SOURCE_PAIR) or all(k not in params for k in SOURCE_PAIR), INVALID)
    plan = None
    if "plan" in data:
        plan = json.loads(data["plan"], object_pairs_hook=wizard.unique_fields)
        check_plan(tool, plan, fields["context"], params)
        details.append("SHA-256 плана · " + fingerprint(plan))
        for key in ("intent", "intentID", "revision"):
            if key in plan and re.fullmatch("[0-9a-f-]{36,40}", str(plan[key])):
                details.append(plan[key])
        if tool in ("outage", "readers", "watcher", "repair"):
            objects = {"outage": lambda: [plan["pod"], *plan["changes"]],
                       "readers": lambda: plan["targets"], "watcher": lambda: [plan["boundary"]["job"]],
                       "repair": lambda: [plan["job"]["metadata"], plan["config"]["metadata"]]}[tool]()
            names = [text_value("job", row["name"]) for row in objects]
            details.append("Объекты · " + ", ".join(names[:16]))
        if tool == "outage":
            details.append(next(title for title, key in DESTINATIONS.items() if plan["mode"] == key))
        if tool == "freshness-activate":
            details.append("Версия 1 → 2. Срок актуальности 300 → 30 с.")
        if tool == "abort":
            rotation = plan["rotation"]
            for key in ("intent-id", "source-revision", "source-digest-sha256"):
                value = rotation[{"intent-id": "intentID", "source-revision": "sourceRevision",
                                  "source-digest-sha256": "sourceDigestSHA256"}[key]]
                details.append(text_value(key, str(value)))
    return params, data, plan, details


def arguments(tool, mode, params, context, output, private):
    """На вход подаются только проверенные поля конкретного шага."""
    keys = set(fields_for(tool, mode))
    wizard.require(set(params) == keys or set(params) == keys - set(SOURCE_PAIR), INVALID)
    script = TOOLS[tool][1]
    argv = ["node", str(wizard.ROOT / "tools/release" / ("authority-" + script + ".mjs")), mode, "--context", context]
    if mode == "plan":
        argv += ["--output", str(output)]
        if tool in ("status", "abort") or tool.startswith("freshness-"):
            argv += ["--action", tool]
        if tool == "freshness-activate":
            proofs = private / "proofs.json"
            wizard.write_json(proofs, [params["admission"], params["promotion"]])
            argv += ["--job-proofs", str(proofs)]
    elif mode in ("apply", "restore", "watch"):
        argv += ["--evidence", str(output)]
        if mode in ("apply", "restore"):
            argv += ["--confirm", CONFIRM[script] if mode == "apply" else "RESTORE-STAGING-AUTHORITY-OUTAGE"]
    if tool == "watcher" and mode != "plan":
        argv += ["--proof", (params["evidence"] if mode == "resume" else str(output)) + ".proof.json"]
    for key, value in params.items():
        if key not in ("admission", "promotion", "operation-id"):
            argv.extend(("--" + key, value))
    return argv


def freshness(plan, value, pinned):
    """Читает только результат подтверждённого задания. Данные потребителей остаются внутри процесса."""
    job = "authority-freshness-" + plan["intent"]
    wizard.require(value["job"] == job and value["intent"] == plan["intent"] and
                   wizard.UID.fullmatch(value["jobUID"]) and wizard.UID.fullmatch(plan["intent"]), INVALID)
    lines = wizard.kubectl_bytes(pinned, "logs", "job/" + job, "-n", NAMESPACE, "-c", "migrate", "--limit-bytes=4194304")
    current = wizard.kubectl(pinned, "get", "job", job, "-n", NAMESPACE, "-o", "json")
    wizard.require(current["metadata"]["uid"] == value["jobUID"] and current["status"]["succeeded"] == 1 and
                   current["metadata"]["annotations"]["kodex.dev/freshness-plan-sha256"] == fingerprint(plan), INVALID)
    samples = [json.loads(row, object_pairs_hook=wizard.unique_fields) for row in lines.splitlines() if row.startswith(b"{")]
    wizard.require(len(samples) == (45 if plan["action"] == "freshness-watch" else 1), INVALID)
    for row in samples:
        wizard.require((row["version"], row["maximumAgeSeconds"]) in ((1, 300), (2, 30)), INVALID)
    last = samples[-1]
    if plan["action"] == "freshness-activate":
        wizard.require(last["version"] == 2 and last["activationId"] == plan["intent"], INVALID)
    return f"Измерений · {len(samples)}. Версия · {last['version']}. Срок актуальности · {last['maximumAgeSeconds']} с."


def rotation(tool, plan, value):
    row = value["state"]
    status = row["status"]
    wizard.require(status in ("EMPTY", "PREPARED", "DELIVERING", "DELIVERED", "PROMOTED", "RETIRED", "ABORTED",
                              "DISTRIBUTING", "WAITING_SWITCH", "SWITCHING", "WAITING_RETIRE", "RETIRING"), INVALID)
    if tool == "rotation-watch":
        wizard.require(row["operationId"] == plan["ownerOperationID"] and status == "RETIRED", INVALID)
    if tool == "abort":
        source = plan["rotation"]
        wizard.require(status == "ABORTED" and row["intentId"] == source["intentID"] and
                       row["sourceRevision"] == source["sourceRevision"] and
                       row["sourceDigestSHA256"] == source["sourceDigestSHA256"], INVALID)
    details = ["Ротация · " + status]
    for key in ("operationId", "intentId", "sourceRevision", "sourceDigestSHA256"):
        if key in row and row[key] is not None and re.fullmatch("[a-f0-9-]{1,64}", str(row[key])):
            details.append(str(row[key]))
    return "\n".join(details)


def report(tool, plan, raw, pinned):
    value = json.loads(raw, object_pairs_hook=wizard.unique_fields)
    if tool == "outage":
        rows = value["states"]
        wizard.require(rows and len(rows) == len(plan["changes"]) and value["intent"] == plan["intent"] and
                       all(row["state"] == "RESTORED" for row in rows), INVALID)
        return "Сетевые правила восстановлены. Проверьте доступ отдельно."
    if tool == "readers":
        rows = value["targets"]
        wizard.require(rows and value["planSHA256"] == fingerprint(plan) and len(rows) == len(plan["targets"]), INVALID)
        if not all(row["state"] == "AFTER" and row["ready"] and row["binariesVerified"] for row in rows):
            return Pending("Готовность и программы читателей пока не подтверждены. Сверьте состояние.")
        return "Читатели готовы. Программы сверены."
    status = value.get("phase", value.get("status"))
    if status == "RUNNING":
        return Pending("Задание выполняется. Выберите «Сверить состояние» с этим планом.")
    if tool in ("repair", "watcher"):
        wizard.require(status == "PASS", INVALID)
        return "Проверка задания прошла."
    wizard.require(status == "SUCCEEDED", INVALID)
    return freshness(plan, value, pinned) if tool.startswith("freshness-") else rotation(tool, plan, value)


def check_local(tool, context, uid):
    if tool in K3S:
        verify_local_k3s(context, uid)


def verify_local_k3s(context, uid):
    wizard.require(context == "default", INVALID)
    current = invoke(["sudo", "-n", "k3s", "kubectl", "--context", "default", "--request-timeout=12s",
                      "get", "namespace", "kube-system", "-o", "jsonpath={.metadata.uid}"], 16)
    wizard.require(current.decode() == uid, INVALID)


def execute(action, fields, approved=None):
    wizard.require(action in ACTIONS, INVALID)
    tool = next(key for key, row in TOOLS.items() if row[0] == fields["tool"])
    mode = next(key for key, title in MODES.items() if title == fields["step"])
    folder = workspace(fields["directory"])
    group = "authority-" + tool + "-" + mode
    params, data, plan, details = inputs(tool, mode, fields)
    if plan:
        group += "-" + fingerprint(plan)
    context = fields["context"]
    with target(fields) as (pinned, identity):
        def scope(operation):
            name = "authority-" + tool + "-" + operation
            sha = fingerprint(plan)
            return Scope(name, identity[1], sha, name + "-" + sha)

        if action == "receipt":
            return receipt(folder, scope(mode) if plan else group, MODES)
        check_local(tool, context, identity[1])
        def binding(document):
            return dict(tool=tool, context=context, cluster=identity[1], executor=identity[2], sha256=fingerprint(document))

        if mode not in ("plan", "observe"):
            saved = folder / ("authority-plan-" + fingerprint(plan) + ".json")
            wizard.require(wizard.read_json(saved) == binding(plan), INVALID)
        if mode == "resume":
            first = json.loads(data["evidence"].splitlines()[0], object_pairs_hook=wizard.unique_fields)
            wizard.require(first["status"] == "INTENT" and first["planSHA256"] == fingerprint(plan), INVALID)
        name = approved.binding[-1] if approved else group + "-" + uuid.uuid4().hex + ".json"
        wizard.require(re.fullmatch(group + "-[0-9a-f]{32}\\.json", name), INVALID)
        output = folder / name
        info = [fields["tool"] + " · " + fields["step"], f"{context} · {identity[1]}", "Исполнитель · " + identity[2]]
        if tool in K3S:
            info.append("Локальная операция через sudo -n k3s на текущем узле.")
        if mode not in ("observe", "plan", "watch"):
            info.append("Операция может изменить испытательный стенд. Подтвердите окно работ.")
        if mode not in ("observe", "resume"):
            info.append("Файл · " + name)
        review = Review(mode, "\n".join(info + details),
                        (params, {k: wizard.checksum(v) for k, v in data.items()}, identity, folder, name))
        if action == "review":
            return review

        def validate():
            wizard.require(wizard.namespace_uid(pinned, "kube-system") == identity[1] and
                           inputs(tool, mode, fields)[:2] == (params, data), INVALID)
        def run():
            with tempfile.TemporaryDirectory(prefix="kodex-authority-") as directory:
                private = Path(directory)
                values = params.copy()
                for key, content in data.items():
                    if key == "evidence":
                        continue
                    copy = private / key
                    copy.touch(mode=0o600)
                    copy.write_bytes(content)
                    values[key] = str(copy)

                def call(phase):
                    argv = arguments(tool, phase, values, context, output, private)
                    return invoke(argv, 1200, keep=4 << 20, kubeconfig=pinned["kubeconfig"])

                raw = call(mode)
                if mode == "plan":
                    created = json.loads(wizard.read_file(output, LIMIT, private=True), object_pairs_hook=wizard.unique_fields)
                    check_plan(tool, created, context, params)
                    digest = fingerprint(created)
                    wizard.require(digest.encode() in raw, INVALID)
                    saved = folder / ("authority-plan-" + digest + ".json")
                    if saved.exists():
                        wizard.require(wizard.read_json(saved) == binding(created), INVALID)
                    else:
                        wizard.write_json(saved, binding(created))
                    return f"План сохранён · {name}\nSHA-256 · {digest}"
                if tool == "outage" and mode != "observe":
                    raw = call("observe")
                message = report(tool, plan, raw, pinned)
                if mode in ("apply", "watch", "restore"):
                    message = type(message)(message + "\nЖурнал · " + name)
                if tool == "watcher":
                    proof = (params["evidence"] if mode == "resume" else str(output)) + ".proof.json"
                    wizard.require(wizard.read_file(Path(proof), LIMIT, private=True), INVALID)
                    message += "\nДоказательство · " + Path(proof).name
                if mode in ("observe", "resume", "restore") and not isinstance(message, Pending):
                    proof = json.loads(raw, object_pairs_hook=wizard.unique_fields)
                    for previous in (("watch", "resume") if tool == "watcher" else ("apply", "resume", "restore")):
                        if previous == mode or previous not in TOOLS[tool][3].split():
                            continue
                        state = "RESUMABLE" if tool == "outage" and previous == "apply" else "VERIFIED"
                        if reconcile(folder, scope(previous), previous, state, proof, evidence=params.get("evidence") if tool in K3S or tool == "watcher" else None):
                            message += "\nЖурнал исходного шага сверен."
                return message

        if mode in ("plan", "observe") or (tool, mode) == ("watcher", "resume"):
            wizard.require(approved == review, INVALID)
            with wizard.lock_directory(folder):
                validate()
                return run()
        evidence = output if tool in K3S or mode == "watch" else None
        return perform(folder, scope(mode), review, approved, run, evidence=evidence, validate=validate)


class AuthorityPanel(OperationPanel):
    def __init__(self, parent, context, kubeconfig):
        super().__init__(parent, "Состояние и восстановление доверия", INTRO)
        self.field("tool", "Операция", options=[row[0] for row in TOOLS.values()])
        self.modes = self.field("step", "Шаг", options=list(MODES.values()))
        self.field("directory", "Личный каталог (0700)", path="directory", readonly=True)
        self.field("context", "Контекст", initial=context)
        self.field("kubeconfig", "Kubeconfig (0600)", path=True, readonly=True, initial=kubeconfig)
        start = self.page.grid_size()[1]
        keys = [*FILES, *TEXT, "mode"]
        for key, title in FILES.items():
            self.field(key, title, path=True, readonly=True)
        for key, title in TEXT.items():
            self.field(key, title, path="directory" if key == "source" else False, readonly=key == "source")
        self.field("mode", "Отключить на время", options=list(DESTINATIONS))
        self.rows = {widget: keys[widget.grid_info()["row"] - start] for widget in self.page.winfo_children()
                     if widget.grid_info()["row"] >= start}
        self.bind(ACTIONS, execute, INTRO)

    def apply_failure(self, fields):
        # Подготовка плана и сверка состояния не открывают новую попытку изменения.
        if fields["step"] == MODES["plan"]:
            return ("План не подтверждён. Проверьте доступ, параметры и файлы в личном каталоге. "
                    "Затем заново проверьте шаг.")
        if fields["step"] == MODES["observe"]:
            return ("Результат не подтверждён. Проверьте доступ и повторите сверку состояния с тем же планом. "
                    "Не повторяйте исходное изменение.")
        return super().apply_failure(fields)

    def invalidate(self, *_):
        tool = next(key for key, row in TOOLS.items() if row[0] == self.values["tool"].get())
        options = TOOLS[tool][3].split()
        self.modes.configure(values=[MODES[key] for key in options])
        if self.values["step"].get() not in self.modes.cget("values"):
            self.modes.current(0)
        mode = next(key for key, title in MODES.items() if title == self.values["step"].get())
        visible = fields_for(tool, mode)
        for widget, key in self.rows.items():
            if key in visible:
                widget.grid()
            else:
                widget.grid_remove()
        self.info = INTRO + (" Используется локальный sudo -n k3s с контекстом default." if tool in K3S else "")
        super().invalidate()
