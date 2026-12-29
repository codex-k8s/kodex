"""Адресная диагностика k3d через операционные проверки поставки."""

from dataclasses import dataclass
import importlib.util
import os
from types import SimpleNamespace

import portable_wizard as wizard
from portable_kubernetes import Panel, _module

capacity = _module("staging-capacity-preflight")
spec = importlib.util.spec_from_file_location("metadata_recovery",
    wizard.ROOT / "tools/release/evicted-pod-metadata-recovery.py")
recovery = importlib.util.module_from_spec(spec)
spec.loader.exec_module(recovery)
absence = recovery.ABSENCE
ACTIONS = {"recovery": "Для восстановления", "bounded-qa": "Для ограниченной проверки",
           "prove": "Проверить процессы", "plan": "Подготовить план",
           "status": "Сверить результат", "apply": "Удалить записи…"}
PAGES = ("Свободное место", "Процессы вытесненных Pod", "Очистка записей Control Plane")
UIDS = ("cluster", "namespace", "server_node", "agent_node")
FAILURES = {
    "KUBECONFIG_FILE_UNAVAILABLE": "Запрос не отправлен. Проверьте владельца, доступ и права 0600 файла kubeconfig.",
    "FILESYSTEM_BUDGET_UNSAFE": "Места недостаточно с учётом порога вытеснения, бюджета и запаса.",
    "NODE_NOT_READY": "Узел не готов. Дождитесь восстановления до продолжения.",
    "DISK_PRESSURE_NOT_CLEAR": "На узле не подтверждено снятие DiskPressure. Дождитесь восстановления.",
    "NODE_IDENTITY_MISMATCH": "UID узла расходится с ожидаемым. Сверьте ведомость установки.",
    "NAMESPACE_IDENTITY_MISMATCH": "UID пространства имён изменился. Сверьте ведомость установки.",
    "FILESYSTEM_STATS_STALE": "Статистика узла устарела. Повторите после её обновления.",
    "KUBERNETES_READ_FAILED": "Проверьте контекст и права на чтение узлов и статистики kubelet.",
    "QA_NODE_STABILITY_UNCONFIRMED": "Стабильная работа узлов ещё не подтверждена.",
    "QA_BUDGET_INVALID": "Рост для ограниченной проверки должен быть больше нуля и не превышать 2 ГиБ.",
    "RESERVE_INVALID": "Для каждого узла нужен запас не менее 5 ГиБ.",
    "RECOVERY_CLEAN_SOURCE_REQUIRED": "Откройте мастер из чистой копии поставки.",
    "RECOVERY_CANDIDATE_COUNT_CHANGED": "Количество вытесненных Pod не совпало с ожидаемым.",
    "RECOVERY_UNKNOWN_STATUS_REQUIRED": "Сначала сверьте результат сохранённой попытки.",
    "RECOVERY_RUNTIME_ABSENCE_NOT_PROVEN": "Остановка процессов не подтверждена. Очистку продолжать нельзя.",
    "RECOVERY_POD_REPLACED": "Обнаружена подмена UID. Сохраните журнал и проверьте состояние установки.",
}
UNKNOWN = "Операция не подтверждена. Проверьте подключения, права и файлы. После начала удаления сверьте результат."


@dataclass(frozen=True)
class Report:
    message: str
    details: str = ""
    digest: str = ""
    connection: str = ""


def measure(action, fields, kubeconfig):
    args = SimpleNamespace(profile=action, budget_bytes=int(fields["budget"]), reserve_bytes=int(fields["reserve"]),
                           **{"expected_" + key + "_uid": fields[key] for key in UIDS})
    data = capacity.inspect(args, capacity.Reader(kubeconfig))
    lines = [data["observedAt"], "Свободно · порог · запас сверх порога после затрат и резерва (байты)"]
    for node in data["nodes"]:
        for name in ("nodefs", "imagefs"):
            fs = node[name]
            threshold = fs.get("admissionFloorBytes", fs["recoveryFloorBytes"])
            margin = fs["remainingAfterBudgetBytes"] - threshold - fs["reserveBytes"]
            lines.append(f"{node['name']} · {name}\n{fs['availableBytes']} · {threshold} · {margin}")
    message = ("Допустима только ограниченная проверка. Готовность к восстановлению не проверялась."
               if action == "bounded-qa" else "Узлы выдерживают указанный бюджет по порогам восстановления.")
    return Report(message + " Место не резервируется.", "\n".join(lines))


def prove(fields, kubeconfig, directory):
    path = wizard.path_of(fields["targets"])
    targets = absence.decode(wizard.read_file(path, 65536, private=True).decode())
    runner = absence.BoundedCommands(directory / "discovery-cache", kubeconfig=kubeconfig)
    result = absence.prove(fields["workload"], fields["deployment"], fields["selector"], targets, runner)
    wizard.require(result["status"] == "PASS" and result["code"] == "EVICTED_POD_PROCESSES_ABSENT",
                   "RECOVERY_RUNTIME_ABSENCE_NOT_PROVEN")
    return Report(f"Остановка процессов подтверждена. Узлов · {result['nodes']}, снимков на узел · "
                  f"{result['snapshots']}, Pod · {result['pods']}. Записи не удалялись.",
                  "\n".join(f"{row['name']} · {row['uid']}" for row in targets))


def read_plan(plan, evidence, kubeconfig, connection):
    value = recovery.private_read(plan)
    recovery.validate_plan(value)
    recovery.validate_proof(value["absence"], value)
    target = value["target"]
    wizard.require(value["evidencePath"] == str(evidence) and value["kubeconfig"] == kubeconfig and
                   value["source"] == recovery.source_identity() and target["context"] == capacity.CONTEXT and
                   all(wizard.UID.fullmatch(target[key]) for key in ("clusterUID", "namespaceUID")),
                   "RECOVERY_PLAN_SOURCE_CHANGED")
    pods = value["preimage"]["pods"]
    lines = [f"{capacity.CONTEXT} · {target['clusterUID']}", f"{capacity.NAMESPACE} · {target['namespaceUID']}",
             "Control Plane · имя Pod · UID · resourceVersion"]
    for row in pods:
        meta = row["metadata"]
        lines.append(f"{meta['name']} · {meta['uid']} · {meta['resourceVersion']}")
    digest = recovery.fingerprint(value)
    lines.append("SHA-256 · " + digest)
    return Report(f"Выбрано записей · {len(pods)}. Сверьте все имена, UID и версии перед удалением.",
                  "\n".join(lines), digest, connection)


def cleanup(action, fields, directory, kubeconfig, connection, approved):
    plan, evidence = directory / "recovery-plan.json", directory / "recovery.jsonl"
    args = [action, "--context", capacity.CONTEXT, "--kubeconfig", kubeconfig,
            "--plan", str(plan), "--evidence", str(evidence), "--absence-attempts", fields["attempts"]]
    if action == "plan":
        wizard.require(not os.path.lexists(plan) and not os.path.lexists(evidence), "RECOVERY_UNKNOWN_STATUS_REQUIRED")
        target = wizard.path_of(fields["target"])
        count = int(fields["count"])
        wizard.require(1 <= count <= 32, "RECOVERY_CANDIDATE_COUNT_CHANGED")
        result = recovery.main([*args, "--target", str(target), "--expected-count", str(count)])
        report = read_plan(plan, evidence, kubeconfig, connection)
        wizard.require(result["status"] == "PLAN_ONLY" and result["planSHA256"] == report.digest,
                       "RECOVERY_PLAN_CHANGED")
        return report
    report = read_plan(plan, evidence, kubeconfig, connection)
    if action == "apply":
        wizard.require(approved and approved.digest == report.digest and approved.connection == connection,
                       "RECOVERY_PLAN_CHANGED")
        args += ["--approved-plan-sha", approved.digest]
    result = recovery.main(args)
    wizard.require(result["status"] in ("COMPLETE", "CONVERGING"), "RECOVERY_OUTCOME_UNKNOWN")
    totals = f"Отсутствуют записи · {result['absent']} из {result['pods']}."
    if result["status"] == "COMPLETE":
        return Report("Завершено. " + totals, report.details)
    if action == "apply":
        return Report(totals + " Дождитесь удаления и сверьте результат.", report.details)
    return Report(totals + " Сверьте список. Продолжение возможно только по прежнему плану.",
                  report.details, report.digest, report.connection)


def execute(action, fields, approved=None):
    wizard.require(action in ACTIONS and fields["context"] == capacity.CONTEXT, "DIAGNOSTIC_SCOPE_REJECTED")
    kubeconfig = fields["kubeconfig"]
    try:
        connection = wizard.checksum(wizard.input_bytes(fields, "kubeconfig", wizard.KUBECONFIG_SIZE_LIMIT, private=True))
        if action in ("recovery", "bounded-qa"):
            return measure(action, fields, kubeconfig)
        directory = recovery.private_directory(wizard.path_of(fields["directory"]))
        with wizard.lock_directory(directory):
            if action == "prove":
                return prove(fields, kubeconfig, directory)
            return cleanup(action, fields, directory, kubeconfig, connection, approved)
    except (ValueError, capacity.Failure, wizard.Rejected) as error:
        # Не показываем вывод дочернего процесса и данные API.
        if str(error) in FAILURES or (action in ("recovery", "bounded-qa") and
                                     isinstance(error, capacity.Failure) and str(error).isidentifier()):
            return Report(FAILURES.get(str(error), "Проверка отклонена. Код отказа · " + str(error)))
        if action == "prove":
            return Report(FAILURES["RECOVERY_RUNTIME_ABSENCE_NOT_PROVEN"])
        return Report(UNKNOWN)


class DiagnosticsPanel(Panel):
    def __init__(self, parent, context, kubeconfig):
        from tkinter.scrolledtext import ScrolledText
        super().__init__(parent, "Диагностика k3d-kodex", "Используйте доверенный kubeconfig локального стенда.")
        self.approved = None
        self.field("mode", "Проверка", options=PAGES)
        self.field("context", "Контекст", initial=context)
        self.field("kubeconfig", "Kubeconfig (0600)", path=True, readonly=True, initial=kubeconfig)
        start = self.page.grid_size()[1]
        for key, name in zip(UIDS, ("kube-system", "kodex-system", "k3d-kodex-server-0", "k3d-kodex-agent-0")):
            self.field(key, "UID " + name)
        self.field("budget", "Пиковый рост, байты")
        self.field("reserve", "Резерв, байты", initial=str(capacity.MIN_RESERVE_BYTES))
        self.buttons({key: ACTIONS[key] for key in ("recovery", "bounded-qa")}, self.start)
        directory = self.page.grid_size()[1]
        self.field("directory", "Личный каталог (0700)", path="directory", readonly=True)
        self.field("workload", "Deployment", options=sorted(absence.WORKLOADS))
        self.field("deployment", "UID Deployment")
        self.field("selector", "Селектор меток")
        self.field("targets", "Список Pod (JSON)", path=True, readonly=True)
        self.buttons({"prove": ACTIONS["prove"]}, self.start)
        cleanup_start = self.page.grid_size()[1]
        self.field("target", "Цель установки (target.json)", path=True, readonly=True)
        self.field("count", "Ожидается Pod (1–32)")
        self.field("attempts", "Попыток чтения процессов", options=("1", "2", "3"))
        self.actions = self.buttons({key: ACTIONS[key] for key in ("plan", "status", "apply")}, self.start)
        self.sections = {}
        for widget in self.page.winfo_children():
            row = widget.grid_info()["row"]
            if row >= start:
                self.sections[widget] = ((0,) if row < directory else (1, 2) if row == directory
                                         else (1,) if row < cleanup_start else (2,))
        self.details = ScrolledText(self.page, width=82, height=10, state="disabled", wrap="word")
        self.details.grid(row=self.page.grid_size()[1], column=0, columnspan=3, sticky="ew")
        for value in self.values.values():
            value.trace_add("write", self.invalidate)
        self.invalidate()

    def invalidate(self, *_):
        mode = PAGES.index(self.values["mode"].get())
        for widget, pages in self.sections.items():
            if mode in pages:
                widget.grid()
            else:
                widget.grid_remove()
        self.show(Report(("Сверьте UID с независимой ведомостью. Учтите одновременную распаковку слоёв "
                          "и кеши всех новых и перезапускаемых реплик BuildKit.",
                          "Только остановленный Deployment профиля hot-reload. Нужен доступ к локальному Docker.",
                          "Только старые записи Evicted у Control Plane с тремя работающими репликами. "
                          "После перерыва выберите прежний каталог и сверьте результат.")[mode]))

    def refresh(self):
        self.actions["apply"].state(["!disabled" if self.approved and not self.pending else "disabled"])

    def show(self, report):
        self.approved = report if report.digest else None
        self.status.set(report.message)
        self.details.configure(state="normal")
        self.details.delete("1.0", "end")
        self.details.insert("1.0", report.details)
        self.details.configure(state="disabled")
        self.refresh()

    def start(self, action):
        from tkinter import messagebox
        fields, approved = self.fields(), self.approved
        if action == "apply":
            if not approved or not messagebox.askokcancel("Удалить записи вытесненных Pod",
                    "Подтвердите проверку каждого UID и версии в списке. Действие необратимо.\n"
                    f"Только k3d-kodex · kodex-system · control-plane\nПлан · {approved.digest}",
                    parent=self.window, default="cancel"):
                return
        # После отказа доступа или сбоя чтения прежний снимок уже не актуален.
        # При отмене подтверждения план остаётся на экране.
        self.show(Report(""))
        self.run(lambda: execute(action, fields, approved), self.show, UNKNOWN,
                 "Обработка запроса. При потере связи после начала удаления потребуется сверка.")
