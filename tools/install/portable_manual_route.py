"""Разовая публикация маршрута владельца во время изоляции клиентского API."""

import ipaddress
from pathlib import Path
import uuid

import model_provider_tls_proof as tls
import portable_wizard as wizard
import provider_catalog_rollout as rollout
from portable_operation import Scope, reconcile, Review, Pending, perform, workspace, INVALID
from portable_maintenance import DocumentPanel
from portable_release_steps import target
from provider_catalog_request import REQUEST_STATES

STEPS = {"extract": "Сохранить каталог", "export-request": "Получить заявку", "tls": "Сверить DNS и TLS",
         "plan": "Собрать план", "approve": "Одобрить план", "apply-next": "Применить следующий шаг",
         "readback": "Сверить публикацию", "reconcile": "Уточнить результат шага",
         "acknowledge": "Подтвердить сохранение исходной версии"}
ACTIONS = {"review": "Проверить шаг", "apply": "Выполнить шаг…"}
PHASES = {"catalog": "Подготовить каталог", "egress-gateway": "Обновить исходящий доступ",
          "secret-broker": "Обновить службу секретов", "stop-control-plane": "Остановить Control Plane",
          "control-plane": "Запустить Control Plane"}
FILES = {"registration": "Выгруженная заявка", "tls-proof": "Свидетельство TLS", "plan": "План публикации",
         "closed-plan": "План остановки API", "closed-evidence": "Журнал остановки API"}
INTRO = ("Для отдельной заявки без автоматической публикации. При потере ответа сначала уточните результат. "
         "Для действий во время изоляции нужен тот же каталог, план и журнал.")
PROGRESS = {"PLANNED": "План подготовлен. Каталог ещё не опубликован.",
            "AWAITING_READBACK": "Ожидается сверка состояния служб.",
            "AWAITING_APPLY": "Изменение ожидает применения.", "AWAITING_DEPLOYMENT": "Службы ещё не готовы.",
            "AWAITING_PHASE_OBSERVATION": "Шаг отправлен. Уточните результат.",
            "PHASE_OBSERVED": "Изменение подтверждено. Проверьте следующий шаг.",
            "AWAITING_PUBLICATION": "Ожидается подтверждение каталога.",
            "UNAPPLIED_PREIMAGE_CONFIRMED": "Исходная версия подтверждена. Снова проверьте шаг.",
            "RECONCILIATION_REQUIRED": "Результат не подтверждён. Уточните состояние без повторного применения."}
CHANGES = ("apply-next", "reconcile", "acknowledge")
OUTPUTS = ("extract", "export-request", "tls", "plan")


def slots(step):
    wizard.require(step in STEPS, INVALID)
    if step in CHANGES:
        return ["plan", "closed-plan", "closed-evidence"]
    if step in ("approve", "readback"):
        return ["plan"]
    if step == "plan":
        return ["registration", "tls-proof"]
    return ["registration"] if step == "tls" else []


def addresses(values):
    result = []
    for value in values:
        item = ipaddress.ip_network(value)
        wizard.require(str(item) == value and item.num_addresses == 1 and item.network_address.is_global and
                       not item.network_address.is_multicast and not item.network_address.is_reserved and
                       not getattr(item.network_address, "ipv4_mapped", None) and
                       not getattr(item.network_address, "scope_id", None), INVALID)
        result.append(value)
    wizard.require(0 < len(result) <= tls.MAXIMUM_PINS and len(set(result)) == len(result), INVALID)
    return result


def read_files(fields, step):
    paths = {key: wizard.path_of(fields[key]) for key in slots(step)}
    wizard.require(len(set(paths.values())) == len(paths) and all(path.resolve() == path for path in paths.values()), INVALID)
    pins = {key: wizard.checksum(wizard.read_file(path, 4 << 20, private=True)) for key, path in paths.items()}
    return paths, pins


def progress(directory, sha):
    path = directory / "operation.json"
    if not path.exists():
        wizard.require(not path.is_symlink(), INVALID)
        return "catalog", False, ""
    raw = wizard.read_file(path, 1 << 20, private=True)
    data = rollout.exact_json(raw)
    seen, intent = data["observed"], data["intent"]
    wizard.require(data["planSha256"] == sha and seen == list(rollout.PHASES[:len(seen)]), INVALID)
    step = rollout.PHASES[len(seen)] if len(seen) < len(rollout.PHASES) else None
    wizard.require(intent is None or step is not None and intent["step"] == step, INVALID)
    return step, intent is not None, wizard.checksum(raw)


def plan_summary(plan):
    catalog = rollout.exact_json(plan["catalog"]["data"]["provider.json"])
    entry = next(row for row in catalog["providers"] if "opencode-" + row["provider_id"] == plan["definitionKey"])
    pins = addresses(entry["address_cidrs"])
    return [plan["requestRef"] + " · " + plan["definitionKey"], "Публичные адреса · " + ", ".join(pins),
            "Сверка уже сохранённого маршрута" if plan["replay"] else "Добавление одного маршрута к каталогу"]


def result(value, step, digest):
    status = value["state"]
    wizard.require(value["planSha256"] == digest and value["schema"] == rollout.RECEIPT_SCHEMA and
                   value["requestState"] in REQUEST_STATES, INVALID)
    if status == "PUBLISHED":
        wizard.require(value["requestState"] == "PUBLISHED", INVALID)
        return "Каталог опубликован. Сверьте готовность API перед возвратом трафика."
    if step == "approve":
        wizard.require(status == value["requestState"] == "APPROVED", INVALID)
        return "План одобрен. Для публикации требуется остановка и изоляция API."
    wizard.require(status in PROGRESS, INVALID)
    prefix = PHASES[value["phase"]] + ". " if "phase" in value else ""
    label = prefix + PROGRESS[status]
    return Pending(label) if status in ("RECONCILIATION_REQUIRED", "AWAITING_PHASE_OBSERVATION") else label


def execute(action, fields, approved=None):
    wizard.require(action in ACTIONS, INVALID)
    step = next(key for key, label in STEPS.items() if label == fields["step"])
    folder = workspace(fields["directory"])
    files, pins = read_files(fields, step)
    ref = fields.get("request", "") if step in ("export-request", "tls", "plan") else ""
    if step in ("export-request", "tls", "plan"):
        wizard.require(rollout.REQUEST_REF.fullmatch(ref), INVALID)
    selected = None
    if step == "tls" and fields.get("addresses"):
        selected = addresses([item.strip() for item in fields["addresses"].split(",")])
    with target(fields) as (pinned, identity):
        state = rollout.State(pinned["context"], Path(pinned["kubeconfig"]))
        source = identity[2]
        details = [fields["step"], f"{pinned['context']} · {identity[1]}", "Исполнитель · " + source]
        digest = pins.get("plan", "")
        journal = None
        plan = request = None
        if ref:
            details.append(ref)
        if step == "tls":
            details.append("Проверить сертификаты · " + (", ".join(selected) if selected else "все адреса из DNS"))
        if digest:
            plan = rollout.load_plan(files["plan"], digest, state)
            wizard.require("reviewAttemptSha256" not in plan and plan["clusterUID"] == identity[1], INVALID)
            request = rollout.request_for_plan(state, plan, digest)
            details += [*plan_summary(plan), "SHA-256 · " + digest, "Состояние заявки · " + request["state"]]
            if step == "approve":
                wizard.require(request["state"] == "SUBMITTED", INVALID)
            if step in CHANGES:
                wizard.require(plan["sourceSha"] == source and request["state"] in
                               ("APPROVED", "APPLYING", "RECONCILIATION_REQUIRED", "PUBLISHED"), INVALID)
                journal = progress(folder, digest)
                phase, pending, _ = journal
                if step == "acknowledge":
                    wizard.require(pending, INVALID)
                if step == "apply-next":
                    wizard.require(not pending and request["state"] != "RECONCILIATION_REQUIRED", INVALID)
                details.append(PHASES[phase] if phase and not plan["replay"] else "Сверить публикацию")
                if pending:
                    details.append("Есть неподтверждённое изменение. Сброс требует сохранения точной исходной версии.")
        if step in OUTPUTS:
            name = approved.binding[-1] if approved else "route-" + step + "-" + uuid.uuid4().hex + ".json"
            wizard.require(name.startswith("route-" + step + "-") and Path(name).name == name, INVALID)
            output = folder / name
            details += ["Файл · " + name, *["SHA-256 · " + value for value in pins.values()]]
        else:
            name = ""
        review = Review(step, "\n".join(details), (identity, folder, files, pins, request, journal, selected, name))
        if action == "review":
            return review

        def scope(operation, phase=None, legacy=""):
            return Scope("route-" + operation, identity[1], digest + "-" + (phase or "final"), legacy)

        def validate():
            wizard.require(wizard.namespace_uid(pinned, "kube-system") == identity[1] and
                           read_files(fields, step) == (files, pins), INVALID)
            if step not in OUTPUTS:
                wizard.require(rollout.request_for_plan(state, plan, digest) == request, INVALID)
            if step in CHANGES:
                wizard.require(progress(folder, digest) == journal, INVALID)

        def run():
            if step in OUTPUTS:
                if step == "extract":
                    record = rollout.extract(state, output)
                    sha = record["catalogSha256"]
                elif step == "export-request":
                    record = rollout.export_request(state, ref, output)
                    sha = record["registrationSha256"]
                elif step == "tls":
                    record = tls.create_proof(state, source, ref, files["registration"], selected, output)
                    sha = record["proofSha256"]
                else:
                    record = rollout.create_plan(state, source, files["registration"], files["tls-proof"], output, ref)
                    sha = record["planSha256"]
                wizard.require(wizard.checksum(wizard.read_file(output, 4 << 20, private=True)) == sha, INVALID)
                return f"Файл сохранён · {name}\nSHA-256 · {sha}"
            if step == "approve":
                record = rollout.approve_plan(state, plan, digest)
            elif step == "readback":
                record = rollout.with_request_state(rollout.observed_catalog(state, plan, digest), request)
            else:
                record = rollout.apply_next(state, plan, digest, folder, files["closed-plan"], files["closed-evidence"],
                                            readback_only=step != "apply-next", acknowledge_unapplied=step == "acknowledge")
            message = result(record, step, digest)
            if step in ("reconcile", "acknowledge") and record.get("phase") == journal[0]:
                if record["state"] in ("PHASE_OBSERVED", "UNAPPLIED_PREIMAGE_CONFIRMED"):
                    verdict = "VERIFIED" if record["state"] == "PHASE_OBSERVED" else "NOT_APPLIED"
                    reconcile(folder, scope("apply-next", journal[0]), "apply-next", verdict, record)
            if step == "readback":
                if record["requestState"] in ("APPROVED", "APPLYING", "PUBLISHED"):
                    reconcile(folder, scope("approve"), "approve", "VERIFIED", record)
                if record["state"] == "PUBLISHED":
                    reconcile(folder, scope("apply-next"), "apply-next", "VERIFIED", record)
            return message

        if step in ("apply-next", "approve"):
            token = wizard.checksum(rollout.compact([digest, journal, request["version"]]))
            group = scope(step, journal[0] if journal else None, "route-" + step + "-" + token)
            return perform(folder, group, review, approved, run, validate=validate)
        wizard.require(approved == review, INVALID)
        with wizard.lock_directory(folder):
            validate()
            return run()


class RoutePanel(DocumentPanel):
    def __init__(self, parent, context, kubeconfig):
        super().__init__(parent, "Отдельная публикация маршрута", INTRO)
        self.field("step", "Шаг", options=list(STEPS.values()))
        self.field("directory", "Личный каталог (0700)", path="directory", readonly=True)
        self.field("context", "Контекст", initial=context)
        self.field("kubeconfig", "Kubeconfig (0600)", path=True, readonly=True, initial=kubeconfig)
        first = self.page.grid_size()[1]
        self.field("request", "Номер заявки")
        self.field("addresses", "CIDR через запятую (пусто — DNS)")
        self.rows = {widget: widget.grid_info()["row"] - first for widget in self.page.winfo_children()
                     if widget.grid_info()["row"] >= first}
        self.document_list()
        self.bind(ACTIONS, execute, INTRO)

    def invalidate(self, *_):
        step = next(key for key, label in STEPS.items() if label == self.values["step"].get())
        for widget, row in self.rows.items():
            if step == "tls" or row == 0 and step in ("export-request", "plan"):
                widget.grid()
            else:
                widget.grid_remove()
        self.show_documents(slots(step), [], FILES)
        super().invalidate()
