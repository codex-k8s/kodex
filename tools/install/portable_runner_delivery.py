"""Переходы исполнителей и остановка допуска образов с поэтапным журналом локального оператора."""

import json
from pathlib import Path
import re
import uuid

import portable_wizard as wizard
from portable_authority import verify_local_k3s
from portable_maintenance import ACTIONS, DocumentPanel
from portable_operation import INVALID, Pending, Review, Scope, invoke, perform, receipt, reconcile, workspace
from portable_release_steps import LIMIT, fingerprint, target

TOOLS = {
    "policy": ("Политика исполнителей", "runner-policy-transition",
               "prepare inspect plan apply recovery-plan recovery-apply"),
    "default": ("Образ по умолчанию", "default-runner-transition", "plan apply inspect"),
    "binding": ("Привязка политики роли", "runtime-role-policy-binding", "plan apply inspect"),
    "worker": ("Полномочия обработчиков", "worker-grant-transition", "inspect plan apply"),
    "proof": ("Удержание подтверждений допуска", "image-admission-proof-hold", "plan apply resume"),
    "pause": ("Пауза допуска образов", "image-admission-quiesce",
              "inspect plan apply observe resume receipt recover recover-resume open-plan open open-resume"),
    "delivery": ("Доставка изменений допуска", "image-admission-hold-delivery",
                 "inspect plan apply observe resume rollback rollback-observe rollback-resume"),
}
STEPS = {
    "prepare": "Подготовить комплект", "inspect": "Сверить состояние", "plan": "Рассчитать план",
    "apply": "Применить план", "recovery-plan": "Запланировать восстановление чтения",
    "recovery-apply": "Восстановить чтение", "observe": "Проверить фазу", "resume": "Продолжить фазу",
    "receipt": "Получить квитанцию паузы", "recover": "Восстановить обработчик",
    "recover-resume": "Продолжить восстановление", "open-plan": "Запланировать открытие",
    "open": "Открыть допуск", "open-resume": "Продолжить открытие",
    "rollback": "Вернуть прежнюю конфигурацию", "rollback-observe": "Сверить возврат",
    "rollback-resume": "Продолжить возврат",
}
PHASES = {
    "worker": "activate overlap rolling settle",
    "policy": "maintenance reader schema admission resources binding control-plane role-image-builder controller resume open",
    "pause": "stop terminal cleanup-reader cleanup ttl-zero",
    "delivery": "pause reader policy-jobs policy-release binding-release open",
    "rollback": "rollback-pause rollback-binding-release rollback-policy-release rollback-policy-jobs rollback-reader rollback-open",
    "proof": "enable disable release",
}
WORKERS = ("control-plane", "secret-broker", "email-bridge", "runtime-controller", "integration-gateway",
           "interaction-gateway", "automation-scheduler", "session-archive", "role-image-builder")
MUTATIONS = ("apply", "recovery-apply", "resume", "recover", "recover-resume", "open", "open-resume",
             "rollback", "rollback-resume")
CONTINUATIONS = {"resume": "apply", "rollback-resume": "rollback", "recover-resume": "recover", "open-resume": "open"}
CONFIRM = {
    "worker": "TRANSITION-STAGING-WORKER-GRANTS", "binding": "APPLY-STAGING-RUNTIME-BINDING",
    "proof": "APPLY_STAGING_IMAGE_PROOF_HOLD", "pause": "APPLY_STAGING_IMAGE_ADMISSION_QUIESCE",
    "delivery": "APPLY_STAGING_IMAGE_ADMISSION_HOLD_DELIVERY",
}
LOCAL = ("pause", "delivery")
HELP = ("Работайте в одном личном каталоге 0700. Выберите фазу штатного исполнителя и документы 0600. "
        "Сначала проверьте шаг. После обрыва выполните сверку до следующей фазы.")
LOCAL_HELP = "Только локальный K3s с уже предоставленным sudo -n и контекстом default. "
FILES = {
    "plan": "План шага", "bundle": "Комплект политики", "runner-source-pin": "Происхождение образа",
    "portable-target": "Переносимая установка", "contract-bundle": "Комплект нового контракта",
    "handoff-proof": "Передача лидерства", "failed-plan": "План прерванного перехода",
    "failed-evidence": "Журнал прерванного перехода", "watcher-plan": "План наблюдения",
    "watcher-evidence": "Журнал наблюдения", "capability": "Проверенные возможности",
    "quiesce-plan": "План паузы", "quiesce-evidence": "Журнал паузы",
    "delivery-plan": "План доставки", "delivery-evidence": "Журнал доставки",
}
TEXT = {
    "runner-reference": "Ссылка на образ runner", "runner-digest": "Дайджест runner (sha256:…)",
    "reader-image": "Образ контроллера допуска", "authority-issuer-image": "Образ издателя",
    "node-readback-image": "Образ для проверки на узлах", "admission-job-image": "Образ задания допуска",
    "admission-tools-image": "Образ инструментов допуска", "buildkit-image": "Образ BuildKit",
    "role-image-builder-image": "Образ сборщика", "rollout-timeout-seconds": "Тайм-аут (30–3600 с)",
    "incident": "Номер задачи восстановления", "job": "Имя задания", "until": "До (UTC, ГГГГ-ММ-ДДTчч:мм:ссZ)",
    "source": "Каталог исходников", "revision": "Коммит исходников", "contract": "Контракт исполнения",
}
CONTRACT = ("Сохранить текущий", "Из проверенных исходников")
BUNDLE = ("portable-target", "runner-source-pin", "contract")
PAUSE_PROOF = ("quiesce-plan", "quiesce-evidence")


def phases(tool, step):
    if (tool in ("worker", "policy", "proof") and step == "plan" or
            tool == "pause" and step in ("apply", "observe", "resume") or
            tool == "delivery" and step not in ("inspect", "plan")):
        return PHASES["rollback" if step.startswith("rollback") else tool].split()
    return ["—"]


def slots(tool, step, phase, worker):
    wizard.require(tool in TOOLS and step in TOOLS[tool][2].split() and phase in phases(tool, step), INVALID)
    if tool == "policy":
        if step == "prepare":
            return ("runner-digest",), (*BUNDLE, "authority-issuer-image", "node-readback-image", "admission-job-image",
                                       "admission-tools-image", "buildkit-image", "role-image-builder-image")
        if step == "recovery-plan":
            return ("failed-plan", "failed-evidence", "reader-image", "incident"), ()
        if step == "recovery-apply":
            return ("plan",), ("rollout-timeout-seconds",)
        if step == "apply":
            return ("plan", "bundle"), (*BUNDLE, "rollout-timeout-seconds")
        if step == "inspect":
            return ("bundle",), (*BUNDLE, "plan")
        return ("bundle", "reader-image"), BUNDLE
    if tool == "default":
        return (("runner-reference",) if step == "plan" else ("plan",)), ("portable-target", "contract-bundle")
    if tool == "binding":
        return ((), ("runner-reference",)) if step == "plan" else (("plan",), ())
    if tool == "worker":
        wizard.require(worker in WORKERS, INVALID)
        if step == "inspect":
            return (), ("plan",)
        handoff = worker == "runtime-controller" and (phase == "rolling" or step == "apply")
        return (("plan",) if step == "apply" else ()), (("handoff-proof",) if handoff else ())
    if step == "inspect":
        return (), ()
    if tool == "proof" and step == "plan":
        return {"enable": ("until",), "disable": (), "release": ("job", "watcher-plan", "watcher-evidence")}[phase], ()
    if tool == "delivery" and step == "plan":
        return ("source", "revision", "capability"), PAUSE_PROOF
    if step == "open-plan":
        return (*PAUSE_PROOF, "delivery-plan", "delivery-evidence"), ()
    return (() if step == "plan" else ("plan",)), ()


def selection(fields):
    tool = next(key for key, row in TOOLS.items() if row[0] == fields["tool"])
    step = next(key for key, title in STEPS.items() if title == fields["step"])
    return tool, step, fields["phase"], fields["worker"]


def text_value(key, value):
    if key == "source":
        path = wizard.path_of(value)
        wizard.require(path.resolve() == path and path.is_dir(), INVALID)
    elif key == "revision":
        wizard.require(re.fullmatch("[a-f0-9]{40}", value), INVALID)
    elif key == "incident":
        wizard.require(re.fullmatch("[1-9][0-9]{0,8}", value), INVALID)
        return "https://github.com/codex-k8s/kodex/issues/" + value
    elif key == "job":
        wizard.require(re.fullmatch("[a-z0-9][a-z0-9-]{0,61}[a-z0-9]", value), INVALID)
    elif key == "until":
        wizard.require(re.fullmatch(r"[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z", value), INVALID)
    elif key == "rollout-timeout-seconds":
        wizard.require(re.fullmatch("[1-9][0-9]{1,3}", value) and 30 <= int(value) <= 3600, INVALID)
    elif key == "runner-digest":
        wizard.require(re.fullmatch("sha256:[a-f0-9]{64}", value), INVALID)
    elif key == "contract":
        wizard.require(value in CONTRACT, INVALID)
    else:
        wizard.require((key.endswith("-image") or key == "runner-reference") and
                       re.fullmatch("[a-z0-9][a-z0-9.:/_-]{1,320}@sha256:[a-f0-9]{64}", value), INVALID)
    return value


def private(path):
    wizard.require(path.resolve() == path, INVALID)
    return wizard.read_file(path, LIMIT, private=True)


def inputs(fields):
    tool, step, phase, worker = selection(fields)
    required, optional = slots(tool, step, phase, worker)
    params, hashes, plan = {}, {}, None
    for key in required + optional:
        value = fields.get(key, "")
        if key in optional and not value:
            continue
        if key in FILES:
            raw = private(wizard.path_of(value))
            hashes[key] = wizard.checksum(raw)
            if key == "plan":
                plan = json.loads(raw, object_pairs_hook=wizard.unique_fields)
                wizard.require(isinstance(plan, dict) and plan, INVALID)
            params[key] = value
        else:
            params[key] = text_value(key, value)
    for first, last in (PAUSE_PROOF, ("buildkit-image", "role-image-builder-image"),
                        ("admission-job-image", "admission-tools-image")):
        wizard.require((first in params) == (last in params), INVALID)
    wizard.require(params.get("contract") != CONTRACT[1] or "runner-source-pin" in params, INVALID)
    if tool == "worker":
        params["target"] = worker
        wizard.require(not plan or plan["target"] == worker, INVALID)
    if phase != "—":
        params["action" if tool == "proof" else "phase"] = phase
    return params, hashes, plan


def confirmation(tool, step, portable):
    if tool == "policy" and step == "recovery-apply":
        return "RECOVER-STAGING-RUNNER-POLICY-READER"
    if tool in ("policy", "default"):
        target_name = "PORTABLE" if portable else "STAGING"
        return "APPLY-" + target_name + ("-DEFAULT-RUNNER" if tool == "default" else "-RUNNER-POLICY")
    if step.startswith("recover"):
        return "RECOVER_STAGING_IMAGE_ADMISSION_QUIESCE"
    if step.startswith("open"):
        return "OPEN_STAGING_IMAGE_ADMISSION_QUIESCE"
    return CONFIRM[tool]


def arguments(tool, step, fields, params, plan, output, journal):
    wizard.require(step in TOOLS[tool][2].split(), INVALID)
    argv = ["node", str(wizard.ROOT / "tools/release" / (TOOLS[tool][1] + ".mjs")), step, "--context", fields["context"]]
    if tool in LOCAL:
        argv.append("--k3s-sudo")
    if tool in ("default", "policy"):
        path = wizard.path_of(fields["kubeconfig"])
        wizard.require(path.resolve() == path, INVALID)
        argv.extend(("--kubeconfig", str(path)))
    for key, value in params.items():
        if key == "plan" and tool == "worker" and step == "inspect":
            continue
        if key == "contract":
            if value == CONTRACT[1]:
                argv.append("--runner-contract-from-source")
            continue
        argv.extend(("--" + key, value))
    if step in MUTATIONS:
        if tool == "policy":
            argv.extend(("--reader-image", text_value("reader-image", plan["readerImage"])))
            if step == "recovery-apply":
                wizard.require(re.fullmatch(r"https://github\.com/codex-k8s/kodex/issues/[1-9][0-9]*", plan["incident"]), INVALID)
                argv.extend(("--incident", plan["incident"]))
        argv.extend(("--confirm", confirmation(tool, step, "portable-target" in params), "--evidence", str(journal)))
    elif tool == "default" and step == "inspect":
        argv.extend(("--evidence", str(output)))
    elif not (tool == "binding" and step == "inspect"):
        argv.extend(("--output", str(output)))
        if tool == "pause" and (step == "receipt" or step == "observe" and journal.exists()):
            argv.extend(("--evidence", str(journal)))
    return argv


def output_record(tool, step, path, raw, plan):
    if tool == "binding":
        value = json.loads(raw, object_pairs_hook=wizard.unique_fields)
        wizard.require(value["status"] == "INSPECTED" and value["id"] == plan["id"] and
                       value["uid"] == plan["uid"] and value["state"] in ("NEW", "OLD"), INVALID)
        changed = value["state"] == "NEW"
        wizard.require(value["specSHA256"] == plan["afterSHA256" if changed else "beforeSHA256"], INVALID)
        return ("Привязка политики подтверждена.", "VERIFIED") if changed else ("Сохраняется прежняя привязка.", None)
    value = json.loads(private(path), object_pairs_hook=wizard.unique_fields)
    wizard.require(isinstance(value, dict) and value, INVALID)
    if tool == "default":
        states = value["states"]
        wizard.require(value["status"] == "INSPECTED" and value["id"] == plan["id"] and
                       len(states) == 2 and {row["name"] for row in states} == {"control-plane", "runtime-controller"}
                       and all(row["status"] in ("OLD", "NEW") for row in states), INVALID)
        if all(row["status"] == "NEW" for row in states):
            return "Образ и обе спецификации проверены.", "VERIFIED"
        return Pending("Обе службы ещё не перешли на новый образ."), None
    if tool == "worker":
        pods = len(value["pods"])
        if plan:
            wizard.require(all(value[key] == plan[key] for key in ("clusterUID", "namespaceUID", "target", "uid")),
                           INVALID)
            if value["specSHA256"] == plan["afterSpecSHA256"]:
                return f"Новая спецификация и активные поды проверены · {pods}", "VERIFIED"
            wizard.require(value["specSHA256"] == plan["beforeSpecSHA256"], INVALID)
            return "Сохраняется прежняя спецификация.", None
        return f"Проверено активных подов · {pods}", None
    if tool == "policy":
        jobs, volumes = value["activeAdmissionJobs"], value["admissionWorkspaces"]
        wizard.require(all(type(v) is int and v >= 0 for v in (jobs, volumes)), INVALID)
        summary = f"Активных заданий допуска · {jobs}. Рабочих томов · {volumes}."
        if plan:
            verified = value["verified"]
            wizard.require(verified["id"] == plan["id"] and verified["phase"] == plan["phase"] and
                           verified["planSHA256"] == fingerprint(plan), INVALID)
            return "Переход по плану подтверждён. " + summary, "VERIFIED"
        return summary, None
    if step in ("observe", "rollback-observe"):
        wizard.require(value["status"] in ("PASS", "WAIT") and value["target"] in ("AFTER", "BEFORE"), INVALID)
        if value["status"] == "PASS" and value["target"] == "AFTER":
            return "Целевое состояние фазы подтверждено. После обрыва завершите сверку журнала через продолжение.", None
        return Pending("Фаза ещё не завершена. Повторите проверку."), None
    return "Проверка завершена. Результат сохранён.", None


def result(tool, step, phase, plan, raw, output, binding):
    if step in ("plan", "prepare", "recovery-plan", "open-plan"):
        record = json.loads(private(output), object_pairs_hook=wizard.unique_fields)
        wizard.require(isinstance(record, dict) and record, INVALID)
        sha = fingerprint(record)
        if tool in (*LOCAL, "proof"):
            wizard.require(raw.decode().strip().endswith("plan: " + sha), INVALID)
        else:
            status = json.loads(raw, object_pairs_hook=wizard.unique_fields)
            if step == "prepare":
                wizard.require(status["status"] == "PREPARED" and
                               status["digest"] == record["resources"][0]["data"]["policySHA256"], INVALID)
            else:
                wizard.require(status["status"] == "PLANNED", INVALID)
        wizard.write_json(output.with_suffix(".binding.json"), dict(binding, sha=sha))
        return f"Файл · {output.name}\nSHA-256 плана · {sha}", None
    if step not in MUTATIONS:
        message, resolution = output_record(tool, step, output, raw, plan)
        if tool != "binding":
            message = type(message)(message + "\nФайл · " + output.name)
        return message, resolution
    value = json.loads(raw.strip().splitlines()[-1], object_pairs_hook=wizard.unique_fields)
    if tool == "pause" and value["status"] == "WAIT" and phase in ("terminal", "cleanup", "ttl-zero"):
        return Pending("Условие пока не выполнено. Проверьте фазу и продолжите по исходному журналу."), None
    wizard.require(value["status"] == "PASS", INVALID)
    if step == "recovery-apply":
        wizard.require(value["kind"] == plan["kind"] == "RUNNER_POLICY_READER_RECOVERY", INVALID)
    elif tool == "proof":
        wizard.require(value["action"] == plan["action"] and value["target"] == plan["target"]["name"], INVALID)
    elif tool in LOCAL:
        wizard.require(value["phase"] == phase, INVALID)
    else:
        wizard.require(value["id"] == plan["id"], INVALID)
        if tool in ("policy", "worker"):
            wizard.require(value["phase"] == plan["phase"], INVALID)
    return "Штатный исполнитель подтвердил шаг.", "VERIFIED"


def summary(tool, step, phase, fields, params, plan, name, identity):
    lines = [fields["tool"] + " · " + fields["step"], fields["context"] + " · " + identity[1],
             "Исполнитель · " + identity[2]]
    if tool in LOCAL:
        lines.append(LOCAL_HELP)
    if phase != "—":
        lines.append("Фаза · " + phase)
    if plan:
        lines.append("SHA-256 плана · " + fingerprint(plan))
        if tool == "policy" and step == "apply":
            lines.append("Операций · " + str(len(plan["operations"])))
        for key in ("nextReference", "runner", "readerImage"):
            if key in plan:
                lines.append("Образ · " + text_value("runner-reference", plan[key]))
        if tool == "proof":
            wizard.require(plan["action"] in PHASES["proof"].split(), INVALID)
            lines.append("Действие · " + plan["action"] + " · " + text_value("job", plan["target"]["name"]))
            if plan["action"] == "enable":
                lines.append("До · " + text_value("until", plan["target"]["until"]))
    for key in sorted(params.keys() & TEXT.keys() - {"source"}):
        lines.append(TEXT[key] + " · " + params[key])
    if tool == "worker":
        lines.append("Служба · " + params["target"])
    if step in MUTATIONS:
        lines.append("Журнал · " + name)
        lines.append("Подтвердите окно работ. Шаг меняет допуск, привязку или рабочие службы. Возможна остановка API.")
    elif tool != "binding" or step == "plan":
        lines.append("Файл · " + name)
    return "\n".join(lines)


def execute(action, fields, approved=None):
    wizard.require(action in ACTIONS, INVALID)
    tool, step, phase, _ = selection(fields)
    params, hashes, plan = inputs(fields)
    folder = workspace(fields["directory"])
    stem = "runner-" + tool + "-"
    name = approved.binding[-1] if approved else stem + uuid.uuid4().hex + ".json"
    wizard.require(re.fullmatch(stem + r"[a-f0-9]{32}\.json", name), INVALID)
    output = folder / name
    wizard.require(not output.exists() and not output.is_symlink(), INVALID)
    journal = None
    if plan:
        saved = Path(params["plan"])
        wizard.require(saved.parent == folder and re.fullmatch(stem + r"[a-f0-9]{32}\.json", saved.name), INVALID)
        journal = saved.with_suffix(".jsonl")
        if tool in ("worker", "policy") and step not in ("recovery-plan", "recovery-apply"):
            phase = plan["phase"]
            wizard.require(phase in PHASES[tool].split(), INVALID)
        if step.startswith(("open", "recover")) and tool == "pause":
            phase = step.split("-")[0]
    with target(fields) as (pinned, identity):
        ns = wizard.namespace_uid(pinned, "kodex-system")
        wizard.require(ns, INVALID)
        binding = dict(tool=tool, context=fields["context"], cluster=identity[1], namespace=ns, executor=identity[2])
        if plan:
            wizard.require(wizard.read_json(saved.with_suffix(".binding.json")) ==
                           dict(binding, sha=fingerprint(plan)), INVALID)

        def journal_hash():
            return wizard.checksum(private(journal)) if journal and (journal.exists() or journal.is_symlink()) else ""

        previous = journal_hash()
        operation = CONTINUATIONS.get(step, step)
        group = Scope(stem + operation, identity[1], fingerprint([plan, phase]))
        if action == "receipt":
            return receipt(folder, group, STEPS)
        if step in CONTINUATIONS:
            wizard.require(previous, INVALID)
        if tool in LOCAL:
            verify_local_k3s(fields["context"], identity[1])
        argv = arguments(tool, step, fields, params, plan, output, journal)
        detail = summary(tool, step, phase, fields, params, plan, journal.name if step in MUTATIONS else name, identity)
        review = Review(step, detail, (identity, ns, argv, hashes, previous, folder.stat().st_ino, name))
        if action == "review":
            return review

        def verify():
            wizard.require(wizard.namespace_uid(pinned, "kube-system") == identity[1] and
                           wizard.namespace_uid(pinned, "kodex-system") == ns, INVALID)
            if tool in LOCAL:
                verify_local_k3s(fields["context"], identity[1])
            if tool in ("policy", "default"):
                with wizard.sealed_connection(fields) as (_, current):
                    wizard.require(current == identity[0], INVALID)

        def validate():
            verify()
            wizard.require(inputs(fields) == (params, hashes, plan) and previous == journal_hash(), INVALID)

        def run():
            raw = invoke(argv, 10800, keep=4 << 20, kubeconfig=pinned["kubeconfig"],
                         connection_binding=identity[0] if tool in ("policy", "default") else None)
            verify()
            wizard.require(inputs(fields) == (params, hashes, plan), INVALID)
            message, resolution = result(tool, step, phase, plan, raw, output, binding)
            if resolution and plan and (step in CONTINUATIONS or step == "inspect"):
                scope = Scope(stem + operation if step in CONTINUATIONS else stem + "apply",
                              identity[1], fingerprint([plan, phase]))
                reconcile(folder, scope, operation if step in CONTINUATIONS else "apply", resolution,
                          dict(step=step, sha=wizard.checksum(raw)), evidence=journal)
            return message

        if step in MUTATIONS:
            # Продолжение сверяет единственный исходный журнал. Новая попытка привязана к его точным байтам.
            attempt = Scope(stem + step, identity[1], fingerprint([plan, phase, previous])) if step in CONTINUATIONS else group
            # Подтверждённая фаза одноразовая. Повтор с прежним планом потерял бы
            # успешную квитанцию при отказе исполнителя открыть журнал второй раз.
            return perform(folder, attempt, review, approved, run, evidence=journal, validate=validate,
                           single_use_plan=True)
        wizard.require(review == approved, INVALID)
        with wizard.lock_directory(folder):
            validate()
            return run()


class RunnerDeliveryPanel(DocumentPanel):
    def __init__(self, parent, context, kubeconfig):
        super().__init__(parent, "Исполнители и допуск образов", HELP)
        self.field("tool", "Операция", options=[row[0] for row in TOOLS.values()])
        self.steps = self.field("step", "Шаг", options=list(STEPS.values()))
        self.field("directory", "Личный каталог (0700)", path="directory", readonly=True)
        self.field("context", "Контекст", initial=context)
        self.field("kubeconfig", "Kubeconfig (0600)", path=True, readonly=True, initial=kubeconfig)
        start = self.page.grid_size()[1]
        self.phase = self.field("phase", "Фаза", options=("—",))
        self.field("worker", "Обработчик", options=WORKERS)
        for key, title in TEXT.items():
            self.field(key, title, path="directory" if key == "source" else False, readonly=key == "source",
                       options=CONTRACT if key == "contract" else ())
        keys = ("phase", "worker", *TEXT)
        self.rows = {widget: keys[widget.grid_info()["row"] - start] for widget in self.page.winfo_children()
                     if widget.grid_info()["row"] >= start}
        self.document_list()
        self.bind(ACTIONS, execute, HELP)

    def invalidate(self, *_):
        tool, step, phase, worker = selection(self.fields())
        available = TOOLS[tool][2].split()
        self.steps.configure(values=[STEPS[key] for key in available])
        if step not in available:
            self.steps.current(0)
            step = available[0]
        choices = phases(tool, step)
        self.phase.configure(values=choices)
        if phase not in choices:
            self.phase.current(0)
            phase = choices[0]
        required, optional = slots(tool, step, phase, worker)
        visible = set(required + optional)
        if phase != "—":
            visible.add("phase")
        if tool == "worker":
            visible.add("worker")
        for widget, key in self.rows.items():
            if key in visible:
                widget.grid()
            else:
                widget.grid_remove()
        self.show_documents(tuple(k for k in required if k in FILES), tuple(k for k in optional if k in FILES), FILES)
        self.table.configure(height=max(1, len(self.table.get_children())))
        self.info = (LOCAL_HELP if tool in LOCAL else "") + HELP
        super().invalidate()
