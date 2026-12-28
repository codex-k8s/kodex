"""Локальное окно адресной поставки. Состав и порядок аргументов определяет профиль выпуска."""

from contextlib import contextmanager
import json
import tempfile
from pathlib import Path
import re
import uuid

import portable_wizard as wizard
from portable_operation import Scope, reconcile, OperationPanel, Pending, Review, invoke, perform, receipt, workspace, INVALID
from portable_policy import fingerprint

MODES = {"plan": "Собрать план", "apply": "Применить", "readback": "Сверить результат",
         "inspect": "Осмотреть состояние", "rollback": "Вернуть прежнюю версию",
         "continue": "Продолжить переход", "recovery-plan": "Подготовить восстановление",
         "recovery-apply": "Применить восстановление"}
# Оператор выбирает сценарий. Список режимов и полей задаётся только в поставке.
TOOLS = {
    "stable-go-release": ("Службы Go", "plan apply inspect readback rollback", "manifest"),
    "stable-frontend-release": ("Control Center", "plan apply inspect readback rollback", "release"),
    "stable-admission-release": ("Проверка допуска образов", "plan apply inspect readback rollback", "publication-plan"),
    "stable-platform-infra": ("Инфраструктура платформы", "plan apply inspect readback rollback", "bootstrap-plan"),
    "stable-system-helm-release": ("Системные пакеты Helm", "plan apply continue inspect readback rollback", "charts"),
    "stable-native-addon-release": ("Встроенные компоненты K3s", "plan apply inspect readback rollback", ""),
    "stable-native-traefik-release": ("Встроенный Traefik", "plan apply inspect readback rollback", ""),
    "stable-public-helm": ("Публичные пакеты Helm", "plan apply continue inspect readback rollback", "charts"),
    "stable-public-identity-plan": ("Исходное состояние публичного входа", "plan", ""),
    "stable-public-clients": ("Клиенты публичного входа", "plan apply continue inspect readback rollback", ""),
    "stable-public-cutover": ("Переключение публичных адресов", "plan apply continue inspect readback rollback", "stage baseline"),
    "stable-node-registry": ("Зеркало реестра на узлах", "plan apply readback rollback", "physical-host"),
    "stable-pull-bootstrap": ("Подготовка получения образов", "plan apply inspect readback", "publication-plan"),
    "stable-registry-release": ("Служба реестра", "plan apply inspect readback rollback", "bootstrap-plan"),
    "node-registry-host-route": ("Маршрут к реестру на узлах", "plan apply readback", ""),
    "artifact-scanner-release": ("Сканер артефактов", "plan apply readback", ""),
    "application-restart": ("Перезапуск службы", "plan apply readback", "target"),
    "restore-hot-go": ("Возврат к локальной сборке Go", "plan apply readback", "recovery-plan source targets"),
    "scoped-release": ("Ограниченный выпуск", "plan apply recovery-plan recovery-apply", "manifest"),
}
PLAN_PROGRAMS = {
    "stable-native-addon-release": "stable-native-plan",
    "stable-native-traefik-release": "stable-native-plan",
    "stable-system-helm-release": "stable-system-helm-plan",
    "stable-public-identity-plan": "stable-public-identity-plan",
}
STAGES = {"Подготовка": "prepare", "Вход": "identity", "Платформа": "platform", "Основной адрес": "canonical"}
TLS = {"До переключения": "before", "После переключения": "after"}
SCOPES = {"Обычный": "", "Переносимый Control Center": "portable-pwa",
          "Переносимый Integration Gateway": "portable-integration-gateway"}
FILES = {"manifest": "Манифест выпуска", "release": "Описание версии", "publication-plan": "План публикации",
         "bootstrap-plan": "План подготовки", "baseline": "Исходный снимок", "plan": "План перехода",
         "recovery-plan": "План восстановления", "journal": "Журнал применения",
         "recovery-journal": "Журнал возврата (если нужен)", "evidence": "Журнал перезапуска"}
FOLDERS = {"charts": "Каталог пакетов Helm", "source": "Каталог исходников"}
TEXT = {"target": "Имя службы", "targets": "Службы через запятую", "incident": "Номер задачи о сбое",
        "physical-host": "Адрес зеркала"}
CHOICES = {"stage": ("Этап", STAGES), "tls-phase": ("Проверка TLS", TLS), "profile": ("Область", SCOPES)}
PLAN = ("plan", "recovery-plan")
CHANGES = ("apply", "rollback", "continue", "recovery-apply")
ACTIONS = {"plan": "Проверить шаг", "apply": "Выполнить шаг…", "status": "Журнал шага"}
NO_JOURNAL = ("stable-node-registry", "stable-pull-bootstrap", "node-registry-host-route",
              "scoped-release", "restore-hot-go", "application-restart", "artifact-scanner-release")
HELM = ("stable-system-helm-release", "stable-public-helm")
REVIEW = ("Выберите операцию и шаг. Сначала соберите план. Для повторной сверки или возврата укажите "
          "исходный план и журнал. Операции доступны только в пределах допуска штатного исполнителя.")
LIMIT = 16 << 20


def fields_for(tool, mode):
    wizard.require(tool in TOOLS and mode in TOOLS[tool][1].split(), INVALID)
    result = TOOLS[tool][2].split() if mode in PLAN else ["plan"]
    if tool in HELM and mode not in PLAN:
        result.append("charts")
    if tool == "stable-public-clients" and mode not in PLAN:
        result.append("tls-phase")
    if tool == "scoped-release":
        result.append("incident" if mode.startswith("recovery-") else "profile")
    if mode in ("inspect", "readback", "rollback", "continue") and tool not in NO_JOURNAL:
        if tool != "stable-go-release" or mode == "rollback":
            result.append("journal")
        if tool in ("stable-native-addon-release", "stable-native-traefik-release") and mode == "rollback":
            result.append("recovery-journal")
    if mode == "readback" and tool == "application-restart":
        result.append("evidence")
    return result


def normalized(key, value):
    if key in CHOICES:
        return CHOICES[key][1][value]
    if key == "incident":
        wizard.require(re.fullmatch(r"[1-9][0-9]{0,15}", value), INVALID)
        return "https://github.com/codex-k8s/kodex/issues/" + value
    if key == "physical-host":
        wizard.require(re.fullmatch(r"[a-z0-9][a-z0-9.-]{0,252}(:[1-9][0-9]{0,4})?", value), INVALID)
    else:
        items = value.split(",") if key == "targets" else [value]
        wizard.require(1 <= len(items) <= 16 and all(re.fullmatch("[a-z][a-z0-9-]{0,62}", item) for item in items),
                       INVALID)
    return value


def plan_details(content):
    value = json.loads(content, object_pairs_hook=wizard.unique_fields)
    plan = value["plan"] if "planSHA256" in value and "plan" in value else value
    digest = fingerprint(plan)
    wizard.require(isinstance(plan, dict) and (value is plan or digest == value["planSHA256"]), INVALID)
    names, images = [], []
    if plan.get("schema") == "kodex.application-restart/v1":
        service = plan["target"]
        wizard.require(re.fullmatch(r"[a-z0-9][a-z0-9.-]{0,62}", service["name"]) and
                       wizard.UID.fullmatch(service["uid"]) and wizard.UID.fullmatch(plan["restartID"]), INVALID)
        names.append(f"kodex-system / {service['name']} · UID {service['uid']} · перезапуск {plan['restartID']}")
    for key in ("name", "target", "deployment"):
        name = plan.get(key)
        if isinstance(name, str) and re.fullmatch(r"[a-z0-9][a-z0-9.-]{0,62}", name):
            names.append(name)
    for key in ("targets", "nodes", "rows", "components"):
        rows = plan.get(key)
        if isinstance(rows, list):
            for row in rows:
                if isinstance(row, dict):
                    asset = row.get("requested", row)
                    image = asset.get("image") if isinstance(asset, dict) else None
                    if isinstance(image, str) and re.search(r"@sha256:[0-9a-f]{64}$", image):
                        images.append(image[-64:])
                    label = row.get("name", row.get("release"))
                    if isinstance(label, str) and re.fullmatch(r"[a-z0-9][a-z0-9.-]{0,62}", label):
                        names.append(label)
    summary = f"SHA-256 плана · {digest}"
    if names:
        summary += "\nОбъекты · " + ", ".join(names[:16])
    if images:
        summary += "\nSHA-256 образов · " + ", ".join(sorted(set(images))[:8])
    return digest, summary


def arguments(tool, mode, params, context, output, digest, executor, kubeconfig):
    """Планы обслуживающих программ передаются их собственным исполнителям без правки содержимого."""
    wizard.require(set(params) == set(fields_for(tool, mode)), INVALID)
    scripts = wizard.ROOT / "tools" / ("deploy" if tool == "artifact-scanner-release" else "release")
    planner = PLAN_PROGRAMS.get(tool) if mode in PLAN else None
    argv = ["node", str(scripts / ((planner or tool) + ".mjs"))]
    if not planner:
        argv.append(mode)
    argv.extend(("--context", context))
    for key, value in params.items():
        if value:
            argv.extend(("--" + key, value))
    if tool == "artifact-scanner-release":
        if mode in PLAN:
            argv.extend(("--plan", str(output)))
    elif tool == "node-registry-host-route":
        argv.extend(("--output" if mode in PLAN else "--evidence", str(output)))
        if mode == "apply":
            argv.extend(("--confirm", "REPAIR-STAGING-REGISTRY-HOST-ROUTES"))
        return argv
    elif tool == "scoped-release":
        if params.get("profile"):
            argv.extend(("--kubeconfig", kubeconfig))
        argv.extend(("--output" if mode in PLAN else "--evidence", str(output)))
        if mode not in PLAN:
            argv.extend(("--confirm", "APPLY-STAGING-APPLICATIONS" if mode == "apply"
                         else "APPLY-STAGING-APPLICATION-RECOVERY"))
        return argv
    else:
        argv.extend(("--output", str(output)))
    if tool == "application-restart" and mode == "apply":
        argv.extend(("--evidence", str(output) + ".restart.jsonl", "--confirm", "RESTART-STAGING-APPLICATION"))
    if mode in CHANGES or mode == "readback" and tool in ("application-restart", "artifact-scanner-release"):
        wizard.require(wizard.HEX.fullmatch(digest), INVALID)
        argv.extend(("--approved-plan-sha", digest))
    if (mode in ("rollback", "continue", "inspect", "readback") and tool in
            (*HELM, "stable-public-clients", "stable-public-cutover")) or mode == "rollback" and tool == "stable-node-registry":
        argv.extend(("--approved-executor-sha", executor))
    return argv


def require_static_connection(view, name):
    """Проверяем единственную пару кластер/пользователь до первого сетевого запроса."""
    try:
        entry, = view["contexts"]
        cluster, = view["clusters"]
        identity, = view["users"]
        remote, user = cluster["cluster"], identity["user"]
        allowed = {"token", "client-certificate-data", "client-key-data"}
        wizard.require(view["current-context"] == entry["name"] == name and cluster["name"] and identity["name"] and
                       entry["context"]["cluster"] == cluster["name"] and entry["context"]["user"] == identity["name"] and
                       "proxy-url" not in remote and "certificate-authority" not in remote and
                       user.keys() <= allowed and all(isinstance(v, str) and v for v in user.values()) and
                       ("token" in user or {"client-key-data", "client-certificate-data"} <= user.keys()), INVALID)
    except (AttributeError, KeyError, TypeError, ValueError):
        raise wizard.Rejected(INVALID) from None


@contextmanager
def target(fields):
    name = fields["context"]
    wizard.require(wizard.CONTEXT_NAME.fullmatch(name) and not re.search("prod", name, re.I), INVALID)
    config = dict(context=name, kubeconfig=fields["kubeconfig"])
    with wizard.sealed_connection(config) as (pinned, hashes):
        view = json.loads(wizard.read_file(Path(pinned["kubeconfig"]), 8 << 20, private=True),
                          object_pairs_hook=wizard.unique_fields)
        require_static_connection(view, name)
        uid = wizard.namespace_uid(pinned, "kube-system")
        executor = invoke(["git", "rev-parse", "HEAD"], 15).decode().strip()
        wizard.require(re.fullmatch("[a-f0-9]{40}", executor) and
                       not invoke(["git", "status", "--porcelain", "--untracked-files=normal"], 30), INVALID)
        yield pinned, (hashes, uid, executor)


def selection(fields):
    tool = next(key for key, (title, _, _) in TOOLS.items() if title == fields["tool"])
    mode = next(key for key, label in MODES.items() if label == fields["mode"])
    return tool, mode


def inputs(tool, mode, fields):
    params, pins, digest, details = {}, [], "", []
    for key in fields_for(tool, mode):
        value = fields[key]
        if key in FILES:
            if key == "recovery-journal" and not value:
                params[key] = ""
                continue
            if not value and (tool, mode, key) == ("stable-frontend-release", "inspect", "journal"):
                params[key] = ""
                details.append("Осмотр без журнала. Завершение перехода не подтверждается.")
                continue
            path = wizard.path_of(value)
            wizard.require(path.resolve() == path, INVALID)
            content = wizard.read_file(path, LIMIT, private=True)
            pins.append(wizard.checksum(content))
            if key == "plan":
                digest, description = plan_details(content)
                if tool == "application-restart":
                    wizard.require(json.loads(content)["schema"] == "kodex.application-restart/v1", INVALID)
                details.append(description)
        elif key in FOLDERS:
            path = wizard.path_of(value)
            wizard.require(path.is_dir() and path.resolve() == path, INVALID)
            pins.append((path.stat().st_dev, path.stat().st_ino))
        else:
            value = normalized(key, value)
            if value:
                details.append(value)
        params[key] = value
    return params, tuple(pins), digest, details


def result(tool, mode, output, raw):
    if mode in PLAN:
        digest, details = plan_details(wizard.read_file(output, LIMIT, private=True))
        if tool != "scoped-release":
            value = json.loads(raw)
            wizard.require(value["status"] in ("PASS", "PLANNED") and value.get("planSHA256", digest) == digest, INVALID)
        return f"План сохранён. Установка не обновлялась.\n{details}\nФайл · {output.name}"
    value = json.loads(raw, object_pairs_hook=wizard.unique_fields)
    if tool == "scoped-release":
        wizard.require(value["results"] and all(item["status"] == "PASS" for item in value["results"]), INVALID)
        status = "PASS"
    else:
        status = value["status"]
    wizard.require(status in ("PASS", "OBSERVED", "RUNNING", "NOT_STARTED", "NOT_CURRENT") and
                   (mode not in CHANGES or status in ("PASS", "RUNNING")), INVALID)
    if status == "RUNNING":
        return Pending("Изменение принято. Запуск ещё идёт. Выберите «Сверить результат» с исходным планом.")
    if status == "NOT_STARTED":
        wizard.require(mode == "readback" and tool == "application-restart", INVALID)
        return "NOT_STARTED · В журнале перезапуска нет записи о запуске. Сверьте журнал исходной попытки."
    if status == "NOT_CURRENT":
        wizard.require(mode == "readback" and tool == "application-restart", INVALID)
        return "NOT_CURRENT · Сейчас действует прежняя версия. Предыдущее выполнение не исключено. Повтор заблокирован."
    message = ("Состояние прочитано. Завершение не подтверждено." if mode == "inspect" or status == "OBSERVED"
               else "Штатная проверка шага прошла.")
    if tool == "stable-frontend-release":
        if mode == "inspect":
            wizard.require(status == "OBSERVED" and value["complete"] is False and value["phase"] in
                           ("SOURCE_UNCHANGED", "SOURCE_QUIESCED", "COMPILED", "COMPILED_QUIESCED"), INVALID)
            message = f"{value['phase']} · {message}"
        else:
            phase = "SOURCE_PROFILE_RESTORED" if mode == "rollback" else "COMPILED_FRONTEND_ROUTE_ONLY"
            wizard.require(status == "PASS" and value["phase"] == phase and value["browser"] == "NOT_RUN", INVALID)
            message = f"{phase} · {message} Проверка в браузере не выполнялась (browser NOT_RUN)."
    if tool == "node-registry-host-route":
        wizard.require(status == "PASS" and value["phase"] == "HOST_ROUTE_ONLY" and value["freshPull"] == "NOT_RUN"
                       and type(value["nodes"]) is int and 1 <= value["nodes"] <= 8, INVALID)
        message = (f"Проверка маршрута реестра прошла. Узлов · {value['nodes']}. "
                   "Получение образа не проверялось (freshPull NOT_RUN).")
    if tool == "restore-hot-go":
        wizard.require(status == "PASS" and value["phase"] == "SPEC_ONLY" and value["servingRuntime"] == "NOT_RUN", INVALID)
        message = "SPEC_ONLY · Сверены только спецификация и метки. Обслуживание запросов не проверено (servingRuntime NOT_RUN)."
    if tool != "artifact-scanner-release":
        report = wizard.read_file(output, LIMIT, private=True)
        wizard.require(report, INVALID)
        message += f" Файл · {output.name}"
    if tool == "application-restart" and mode == "apply":
        message += f"\nЖурнал · {output.name}.restart.jsonl"
    if mode in CHANGES:
        message += " Отдельно сверьте состояние служб."
    return message


@contextmanager
def sealed_inputs(tool, params, pinned, identity, folder, digest):
    """Фиксирует план для двух исполнителей без параметра утверждённого хеша."""
    values = params.copy()
    kubeconfig = Path(pinned["kubeconfig"])
    with tempfile.TemporaryDirectory(prefix="kodex-approved-plan-") as private:
        if tool in ("scoped-release", "node-registry-host-route") and "plan" in values:
            data = wizard.read_file(Path(values["plan"]), LIMIT, private=True)
            wizard.require(plan_details(data)[0] == digest, INVALID)
            approved = Path(private) / "plan.json"
            wizard.write_json(approved, json.loads(data, object_pairs_hook=wizard.unique_fields))
            values["plan"] = str(approved)
        if tool != "scoped-release" or not values.get("profile"):
            yield values, str(kubeconfig)
            return
        # Переносимый план закрепляет имя файла. В каталоге остаётся только имя снимка в плане.
        name = identity[0]["resolvedKubeconfigSHA256"]
        wizard.require(wizard.HEX.fullmatch(name), INVALID)
        path = folder / (".connection-" + name)
        path.symlink_to(kubeconfig)
        try:
            yield values, str(path)
        finally:
            path.unlink()


def execute(action, fields, approved=None):
    wizard.require(action in ACTIONS, INVALID)
    tool, mode = selection(fields)
    folder = workspace(fields["directory"])
    params, pins, digest, details = inputs(tool, mode, fields)
    if action == "status" and digest:
        content = wizard.read_file(Path(params["plan"]), LIMIT, private=True)
        value = json.loads(content, object_pairs_hook=wizard.unique_fields)
        plan = value["plan"] if "planSHA256" in value and "plan" in value else value
        uid = plan.get("clusterUID")
        if isinstance(uid, str) and wizard.UID.fullmatch(uid):
            wizard.require(fingerprint(plan) == digest, INVALID)
            return receipt(folder, Scope(tool + "-" + mode, uid, digest), MODES)
    with target(fields) as (pinned, identity):
        _, uid, executor = identity

        def scope(operation):
            return Scope(tool + "-" + operation, uid, digest)

        if action == "status":
            return receipt(folder, scope(mode) if digest else tool + "-" + mode, MODES)
        name = (approved.binding[-1] if approved else f"{tool}-{mode}-{uuid.uuid4().hex}.json")
        wizard.require(re.fullmatch(tool + "-" + mode + "-[0-9a-f]{32}\\.json", name), INVALID)
        output = folder / name
        change = ("Шаг изменит состояние. При потере ответа сначала проверьте результат." if mode in CHANGES else
                  "Будет выполнена проверка с сохранением отчёта, если он предусмотрен.")
        summary = "\n".join([f"{fields['tool']} · {fields['mode']}", change, f"{pinned['context']} · {uid}",
                             f"Исполнитель · {executor}", *details, f"Каталог · {folder}", f"Файл шага · {name}"])
        if tool == "application-restart" and mode == "apply":
            summary += f"\nЖурнал перезапуска · {name}.restart.jsonl"
        review = Review(mode, summary, (identity, params, pins, folder.stat().st_ino, name))
        if action == "plan":
            return review

        def validate():
            wizard.require(wizard.namespace_uid(pinned, "kube-system") == uid and
                           inputs(tool, mode, fields)[:2] == (params, pins), INVALID)
        def apply():
            with sealed_inputs(tool, params, pinned, identity, folder, digest) as (values, kubeconfig):
                command = arguments(tool, mode, values, pinned["context"], output, digest, executor, kubeconfig)
                accepted = {2: ("NOT_STARTED", "NOT_CURRENT")} if (tool, mode) == ("application-restart", "readback") else None
                raw = invoke(command, 3600, keep=4 << 20, kubeconfig=pinned["kubeconfig"], accept_status=accepted)
            message = result(tool, mode, output, raw)
            if mode != "readback":
                return message
            value = json.loads(raw, object_pairs_hook=wizard.unique_fields)
            wizard.require(plan_details(wizard.read_file(Path(params["plan"]), LIMIT, private=True))[0] == digest, INVALID)
            evidence = params.get("journal") or params.get("evidence")
            if tool == "application-restart":
                submitted = json.loads(wizard.read_file(Path(params["plan"]), LIMIT, private=True))
                actual = wizard.read_json(output)
                wizard.require(fingerprint(submitted) == digest and value["planSHA256"] == digest and
                               value["restartID"] == submitted["restartID"] and
                               actual["schema"] == "kodex.application-restart-receipt/v1" and
                               all(actual[key] == value[key] for key in ("status", "restartID", "planSHA256")), INVALID)
            if value["status"] not in ("PASS", "NOT_STARTED"):
                return message
            verdict = "NOT_APPLIED" if value["status"] == "NOT_STARTED" else "VERIFIED"
            for previous in ("apply", "continue"):
                if reconcile(folder, scope(previous), previous, verdict, value, evidence=evidence):
                    message += (" Действие не начиналось. Можно заново проверить план." if verdict == "NOT_APPLIED"
                                else " Исходная попытка подтверждена.")
            return message

        if mode in CHANGES:
            journal = None
            if tool == "application-restart":
                journal = str(output) + ".restart.jsonl"
            elif tool not in NO_JOURNAL and tool != "stable-go-release":
                journal = params.get("journal", str(output))
            # План перезапуска содержит уникальный restartID. Смена имени журнала не создаёт новый перезапуск.
            return perform(folder, scope(mode), review, approved, apply, evidence=journal, validate=validate,
                           single_use_plan=(tool, mode) == ("application-restart", "apply"))
        wizard.require(review == approved, INVALID)
        with wizard.lock_directory(folder):
            validate()
            return apply()


class ReleasePanel(OperationPanel):
    def __init__(self, parent, context, kubeconfig):
        super().__init__(parent, "Пошаговое обновление служб", REVIEW)
        self.field("tool", "Операция", options=[item[0] for item in TOOLS.values()])
        self.modes = self.field("mode", "Шаг", options=list(MODES.values()))
        self.field("directory", "Личный каталог (0700)", path="directory", readonly=True)
        self.field("context", "Контекст", initial=context)
        self.field("kubeconfig", "Kubeconfig (0600)", path=True, readonly=True, initial=kubeconfig)
        start = self.page.grid_size()[1]
        keys = [*FILES, *FOLDERS, *TEXT, *CHOICES]
        for key in keys:
            if key in CHOICES:
                self.field(key, CHOICES[key][0], options=tuple(CHOICES[key][1]))
            elif key in TEXT:
                self.field(key, TEXT[key])
            else:
                self.field(key, (FILES | FOLDERS)[key], path="directory" if key in FOLDERS else True, readonly=True)
        self.rows = {widget: keys[widget.grid_info()["row"] - start] for widget in self.page.winfo_children()
                     if widget.grid_info()["row"] >= start}
        from tkinter import ttk
        self.clear_journal = ttk.Button(self.page, text="Без журнала", command=lambda: self.values["journal"].set(""))
        self.clear_journal.grid(row=start + keys.index("journal"), column=3, padx=4)
        self.controls.append(self.clear_journal)
        self.bind(ACTIONS, execute, REVIEW)

    def apply_failure(self, fields):
        _, mode = selection(fields)
        if mode in CHANGES:
            return super().apply_failure(fields)
        if mode in PLAN:
            return ("План выпуска не подтверждён. Проверьте доступ, параметры и файлы в личном каталоге. "
                    "Затем заново проверьте шаг.")
        return ("Сверка выпуска не завершена. Проверьте доступ и повторите сверку с тем же планом. "
                "До подтверждения результата не повторяйте изменение.")

    def invalidate(self, *_):
        tool, mode = selection(self.fields())
        options = TOOLS[tool][1].split()
        self.modes.configure(values=[MODES[key] for key in options])
        if mode not in options:
            self.modes.current(0)
            mode = options[0]
        if (tool, mode) == ("stable-frontend-release", "inspect"):
            self.clear_journal.grid()
        else:
            self.clear_journal.grid_remove()
        visible = fields_for(tool, mode)
        for widget, key in self.rows.items():
            if key in visible:
                widget.grid()
            else:
                widget.grid_remove()
        super().invalidate()
