"""Адресная сверка исполнения и обслуживание контроллера с локальными правами оператора."""

import json
import os
from pathlib import Path
import re
import subprocess
import tempfile
import uuid

import portable_wizard as wizard
from portable_operation import (
    INVALID, OperationPanel, Review, Scope, invoke, perform, prior, receipt, reconcile, witness, workspace,
)
from portable_release_steps import fingerprint, target

STEPS = {"queue": "Обновить исходники с очередью", "component": "Сверить экземпляры контроллера",
         "handoff": "Передать лидерство и вернуть", "pod": "Проверить процесс Pod",
         "continuation": "Сверить продолжение хода", "mcp": "Проверить доступность MCP"}
ACTIONS = {"review": "Проверить", "apply": "Выполнить…", "readback": "Сверить результат"}
HINTS = {
    "queue": "Только k3d-kodex и горячая ветка #1797. Нужны чистые связанные рабочие копии и эталонный ELF Control Plane.",
    "component": "Сверьте число активных Pod с ожидаемым состоянием. Для конкретной версии укажите SHA-256 спецификации.",
    "handoff": "Только свободный стенд с двумя экземплярами. Проверка приостанавливает процессы по очереди.",
    "pod": "Только на узле staging с правами root. Выберите закрытую привязку хода, созданную при проверке поставки.",
    "continuation": "Только чтение через унаследованное подключение PostgreSQL владельца. Текст сообщения не выводится.",
    "mcp": "Только чтение через унаследованное подключение PostgreSQL владельца. Проверяется текущее состояние.",
}
MODES = {"Готовы": "ready", "Остановлены": "stopped"}
RELEASE = wizard.ROOT / "tools/release"
QUEUED = wizard.ROOT / "tools/dev/queued-runtime-source-update.mjs"
NAMESPACE = "kodex-system"
DATABASE = {
    "continuation": ("runtime-continuation-content-readback.mjs", {
        "organization-ref": "Организация", "run-ref": "Запуск", "revision-ref": "Ревизия",
        "revision-version": "Версия ревизии", "revision-digest": "SHA-256 ревизии",
        "session-ref": "Сеанс", "turn-ref": "Ход", "attempt": "Попытка"}),
    "mcp": ("managed-mcp-health-readback.mjs", {
        "connection-ref": "Подключение", "agent-ref": "Сотрудник", "connection-version": "Версия подключения",
        "resolve-ref": "Назначение поиска библиотеки", "resolve-version": "Версия поиска",
        "query-ref": "Назначение запроса документации", "query-version": "Версия запроса"}),
}
PG_KEYS = ("PATH", "PGHOST", "PGHOSTADDR", "PGPORT", "PGDATABASE", "PGUSER", "PGPASSWORD", "PGPASSFILE",
           "PGSERVICE", "PGSERVICEFILE", "PGSSLMODE", "PGSSLROOTCERT", "PGSSLCERT", "PGSSLKEY")
SHA = re.compile("[a-f0-9]{40}")


def decode(raw):
    return json.loads(raw, object_pairs_hook=wizard.unique_fields)


def number(value):
    wizard.require(type(value) is int and 0 <= value < 2**53, INVALID)
    return value


def database(step, fields):
    """Фиксированные CLI сами проверяют транспорт, область, запрос и закрытую проекцию результата."""
    tool, keys = DATABASE[step]
    args = ["node", str(RELEASE / tool)]
    for key in keys:
        value = fields[key]
        grammar = ("[1-9][0-9]{0,15}" if key.endswith("version") or key == "attempt" else
                   "[a-f0-9]{64}" if key.endswith("digest") else "[A-Za-z0-9_-]{8,96}")
        wizard.require(re.fullmatch(grammar, value), INVALID)
        args.extend(("--" + key, value))
    raw = subprocess.run(args, cwd=wizard.ROOT, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
                         stderr=subprocess.DEVNULL, check=True, timeout=22,
                         env={key: os.environ[key] for key in PG_KEYS if key in os.environ}).stdout
    data = decode(raw)
    if step == "continuation":
        if data["status"] == "NOT_FOUND":
            return "Для этой версии и попытки продолжение не найдено."
        wizard.require(data["status"] == "OBSERVED", INVALID)
        flags = {True: "да", False: "нет", None: "нет данных"}
        count = number(data["noticeCount"])
        length = number(data["bytes"]) if data["bytes"] is not None else "нет данных"
        return (f"Размер в байтах · {length}. Пустой текст · {flags[data['trimEmpty']]}. "
                f"UTF-8 · {flags[data['validUTF8']]}. Нулевой символ · {flags[data['hasNUL']]}.\n"
                f"Уведомлений · {count}. Текст совпадает · {flags[data['noticeContentMatches']]}. "
                f"Отпечаток совпадает · {flags[data['noticeDigestMatches']]}.")
    summary = {"CURRENT_HEALTH_FRESH": "Действующая проверка подтверждена.",
               "CURRENT_HEALTH_PENDING": "Проверка ещё выполняется.",
               "CURRENT_CONFLICT_CANDIDATE": "Обнаружены расхождения. Сверьте настройки и назначения."}[data["status"]]
    facts = data["evidence"]
    causes = data["causes"]
    wizard.require(all(re.fullmatch("CURRENT_[A-Z_]{1,60}", cause) for cause in causes), INVALID)
    return (f"{summary}\nСовпадает назначений · {number(facts['matchedGrantCount'])} из "
            f"{number(facts['requiredGrantCount'])}. Причина прежнего отказа неизвестна.\n" + ", ".join(causes))


def run(config, argv, timeout=90, **kwargs):
    return decode(invoke(["node", *map(str, argv)], timeout, kubeconfig=config["kubeconfig"], keep=131072, **kwargs))


def component(config, mode, expected=""):
    deployment = wizard.kubectl(config, "-n", NAMESPACE, "get", "deployment/runtime-controller", "-o", "json")
    actual = deployment["metadata"]["uid"]
    spec = deployment["spec"]
    stamp = fingerprint(spec)
    wizard.require(wizard.UID.fullmatch(actual) and (not expected or expected == stamp),
                   INVALID)
    data = run(config, [RELEASE / "component-serving-readback.mjs", config["kubeconfig"], config["context"],
                        actual, mode], payload=json.dumps({"spec": spec}).encode())
    wizard.require(data["deploymentUID"] == actual and data["mode"] == mode, INVALID)
    count = number(data["activePods"])
    ok = data["confirmed"] is True and count == (0 if mode == "stopped" else spec["replicas"])
    status = "Состояние подтверждено." if ok else "Состояние не подтверждено."
    return f"{status} Активных Pod · {count}.\nDeployment · {actual}\nSHA-256 спецификации · {stamp}"


def pod(config, fields, folder, cluster, namespace):
    wizard.require(os.geteuid() == 0 and re.fullmatch("[0-9]{4,7}", fields["timeout"]) and
                   1000 <= int(fields["timeout"]) <= 1200000, INVALID)
    binding = decode(wizard.read_file(wizard.path_of(fields["binding"]), 2 << 20, private=True))
    wizard.require(binding["clusterUID"] == cluster and binding["namespaceUID"] == namespace, INVALID)
    with tempfile.TemporaryDirectory(dir=folder) as temp:
        path = Path(temp) / "binding.json"
        wizard.write_json(path, binding)
        output = folder / ("runtime-pod-" + uuid.uuid4().hex + ".json")
        raw = invoke(["node", str(RELEASE / "runtime-pod-observe.mjs"), "--context", config["context"],
                      "--binding", str(path), "--output", str(output), "--timeout-ms", fields["timeout"]],
                     int(fields["timeout"]) // 1000 + 100, kubeconfig=config["kubeconfig"])
    proof = wizard.read_json(output)
    wizard.require(raw.decode().strip() == "Runtime Pod proof: " + fingerprint(proof) and
                   proof["status"] == "PASS" and proof["bindingSHA256"] == fingerprint(binding) and
                   proof["revisionDigest"] == binding["revisionDigest"] and wizard.UID.fullmatch(proof["podUID"]) and
                   wizard.HEX.fullmatch(proof["revisionDigest"]), INVALID)
    return (f"Процесс подтверждён. Pod · {proof['podUID']}\nРевизия · {proof['revisionDigest']}\n"
            f"Доказательство · {output.name}")


def command(step, config, fields):
    if step == "handoff":
        return [RELEASE / "runtime-leader-handoff.mjs", "--context", config["context"]]
    wizard.require(step == "queue" and config["context"] == "k3d-kodex" and
                   SHA.fullmatch(fields["previous"]) and SHA.fullmatch(fields["target"]), INVALID)
    paths = [wizard.path_of(fields[key]) for key in ("source", "hot", "binary")]
    wizard.require(all(p.resolve() == p for p in paths) and paths[2].is_file() and
                   0 < paths[2].stat().st_size <= 512 << 20, INVALID)
    return [QUEUED, *paths[:2], fields["previous"], fields["target"], paths[2]]


def preview(step, config, argv, cluster, namespace):
    plan = run(config, [*argv, "--inspect", *(["plan"] if step == "handoff" else [])], 220)
    wizard.require(plan["status"] == "PLANNED" and plan["clusterUID"] == cluster and
                   plan["namespaceUID"] == namespace and wizard.UID.fullmatch(plan["uid"]) and
                   wizard.HEX.fullmatch(plan["planSHA256"]), INVALID)
    if step == "queue":
        wizard.require(SHA.fullmatch(plan["previous"]) and SHA.fullmatch(plan["target"]) and
                       all(wizard.HEX.fullmatch(plan[key]) for key in ("queueSHA256", "pins", "servingELF", "template")),
                       INVALID)
        detail = (f"Ревизии · {plan['previous']} → {plan['target']}\nELF · {plan['servingELF']}\n"
                  f"SHA-256 очереди · {plan['queueSHA256']}\n"
                  f"Заданий в очереди · {number(plan['queuedNodes'])}. Контроллер остановится до сверки новой версии. "
                  "Рабочая копия перейдёт вперёд без слияния изменений.")
    else:
        wizard.require(len(plan["pods"]) == 2 and all(wizard.UID.fullmatch(item["uid"]) for item in plan["pods"])
                       and plan["leaderUID"] in {item["uid"] for item in plan["pods"]}, INVALID)
        detail = "Приостановить и возобновить оба процесса. Возможна пауза очереди.\n"
        for item in plan["pods"]:
            role = "Лидер" if item["uid"] == plan["leaderUID"] else "Резерв"
            detail += f"{role} · {item['uid']} · старт {number(item['startTicks'])}\n"
    return plan, detail


def check(step, config, argv, plan, proof):
    if step == "handoff":
        raw = wizard.read_file(proof, 1 << 20, private=True)
        result = run(config, [*argv, "--readback", proof], 220)
        wizard.require(result["status"] == "PASS" and result["proofSHA256"] == fingerprint(decode(raw)) and
                       result["planSHA256"] == plan["planSHA256"] and wizard.UID.fullmatch(result["id"]), INVALID)
        return f"Лидерство передано и возвращено. Подтверждение · {result['id']}.\nФайл · {proof.name}"
    wizard.require(wizard.read_json(proof) == dict(plan, status="DRAINED"), INVALID)
    result = run(config, [*argv, "--readback"], 150)
    wizard.require(result["status"] == "OBSERVED" and
                   all(result[k] == plan[k] for k in ("clusterUID", "namespaceUID", "uid", "template",
                                                       "previous", "target", "servingELF")), INVALID)
    return (f"До возобновления обработки очередь совпала. Подтверждена готовность контроллера · {result['uid']}.\n"
            f"Проверена ревизия {result['target']}.")


def transition(action, step, config, identity, namespace, fields, folder, approved):
    cluster = identity[1]
    argv = command(step, config, fields)
    group = Scope("runtime-" + step, cluster, namespace)
    inputs = fingerprint([identity, namespace, list(map(str, argv))])
    if action == "readback":
        with wizard.lock_directory(folder):
            record = prior(folder, group)
            wizard.require(record and record["action"] == step, INVALID)
            path = folder / ("runtime-" + record["attempt"] + ".json")
            info = wizard.read_json(path)
            anchor = fingerprint(info)
            wizard.require(info["inputs"] == inputs and record["evidence"] == witness(anchor), INVALID)
            plan = info["plan"]
            message = check(step, config, argv, plan, path.with_suffix(".proof.json"))
            reconcile(folder, group, step, "VERIFIED", plan, evidence=anchor)
            return message + "\n" + receipt(folder, group, STEPS)
    plan, detail = preview(step, config, argv, cluster, namespace)
    anchor = fingerprint(dict(plan=plan, inputs=inputs))
    summary = (f"{STEPS[step]} · {config['context']}\nКластер · {cluster} · {NAMESPACE} · {namespace}\n"
               f"Контроллер · {plan['uid']}\n{detail}\nПлан · {plan['planSHA256']}")
    review = Review(step, summary, (inputs, folder, folder.stat().st_ino, plan))
    if action == "review":
        return review

    def apply():
        record = prior(folder, group)
        path = folder / ("runtime-" + record["attempt"] + ".json")
        wizard.write_json(path, dict(plan=plan, inputs=inputs))
        proof = path.with_suffix(".proof.json")
        args = [*argv, "--reviewed-plan-sha256", plan["planSHA256"]]
        if step == "handoff":
            args.extend(("--evidence", path.with_suffix(".jsonl"), "--output", proof,
                         "--confirm", "OBSERVE-IDLE-RUNTIME-LEADER-HANDOFF"))
        else:
            args.append(proof)
        result = run(config, args, 1050 if step == "handoff" else 600)
        wizard.require(result["status"] == "PASS", INVALID)
        return check(step, config, argv, plan, proof)

    return perform(folder, group, review, approved, apply, evidence=anchor)


def execute(action, fields, approved=None):
    wizard.require(action in ACTIONS, INVALID)
    step = next(key for key, label in STEPS.items() if label == fields["step"])
    wizard.require(action != "apply" or (step in ("queue", "handoff") and approved and approved.action == step),
                   INVALID)
    if step in DATABASE:
        return database(step, fields)
    with target(fields) as (config, identity):
        if step == "component":
            return component(config, MODES[fields["mode"]], fields["spec"])
        info = wizard.kubectl(config, "get", "namespace", NAMESPACE, "-o", "json")["metadata"]
        wizard.require(info.get("labels", {}).get("kodex.dev/environment") == "staging" and
                       wizard.UID.fullmatch(info["uid"]), INVALID)
        folder = workspace(fields["directory"])
        if step == "pod":
            return pod(config, fields, folder, identity[1], info["uid"])
        return transition(action, step, config, identity, info["uid"], fields, folder, approved)


class RuntimePanel(OperationPanel):
    def __init__(self, parent, context, kubeconfig):
        super().__init__(parent, "Состояние служб", HINTS["queue"])
        self.field("step", "Операция", options=list(STEPS.values()))
        self.rows = {}

        def add(steps, key, title, **kwargs):
            row = self.page.grid_size()[1]
            self.field(key, title, **kwargs)
            self.rows[row] = (steps, self.page.grid_slaves(row=row))

        cluster = ("queue", "handoff", "component", "pod")
        add(cluster, "context", "Контекст", initial=context)
        add(cluster, "kubeconfig", "Kubeconfig (0600)", path=True, readonly=True, initial=kubeconfig)
        add(("queue", "handoff", "pod"), "directory", "Личный каталог (0700)", path="directory", readonly=True)
        add(("queue",), "hot", "Рабочая копия стенда", path="directory", readonly=True)
        add(("queue",), "source", "Новая рабочая копия", path="directory", readonly=True)
        add(("queue",), "previous", "Исходный SHA")
        add(("queue",), "target", "Целевой SHA")
        add(("queue",), "binary", "Эталонный ELF", path=True, readonly=True)
        add(("component",), "mode", "Ожидаемое состояние", options=list(MODES))
        add(("component",), "spec", "Ожидаемый SHA-256 (если известен)")
        add(("pod",), "binding", "Привязка хода (0600)", path=True, readonly=True)
        add(("pod",), "timeout", "Ожидание от 1000 до 1200000 мс", initial="120000")
        for step, (_, keys) in DATABASE.items():
            for key, title in keys.items():
                add((step,), key, title)
        self.bind(ACTIONS, execute, HINTS["queue"])

    def invalidate(self, *_):
        step = next(key for key, label in STEPS.items() if label == self.values["step"].get())
        self.info = HINTS[step]
        for steps, controls in self.rows.values():
            for control in controls:
                if step in steps:
                    control.grid()
                else:
                    control.grid_remove()
        for key in ("apply", "readback"):
            button = self.action_buttons[key]
            if step not in ("queue", "handoff"):
                button.pack_forget()
            elif not button.winfo_manager():
                button.pack(side="left", padx=3)
        super().invalidate()
