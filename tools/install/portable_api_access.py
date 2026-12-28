"""Адресные сетевые правила API и таймер текущего оператора."""

import ipaddress
import json
import os
from pathlib import Path
import re
import tempfile

import portable_wizard as wizard
from portable_local_history import LocalHistory
from portable_operation import (INVALID, UNRESOLVED, OperationPanel, Review, digest, invoke, prior,
                                reconcile, witness, workspace)
from portable_policy import fingerprint
from portable_release_steps import target

STEPS = {"policy": "Применить правило доступа к API", "reconcile": "Обновить адреса API стенда",
         "timer": "Установить таймеры оператора"}
ACTIONS = {"review": "Проверить", "apply": "Выполнить…", "readback": "Сверить результат"}
HINTS = {"policy": "Будут проверены адреса, проект правила и права пользователя на сервере. "
                   "Для записи нужен допуск владельца при запуске мастера.",
         "reconcile": "Будут обновлены только адреса готовых узлов управления в действующих правилах k3d-kodex.",
         "timer": "Выберите постоянный каталог и ~/.kube/config. Сохраните исходники и планы по прежним путям. "
                  "Таймер запускается от вашего имени даже после выхода. Для включения может потребоваться sudo."}
NAME = re.compile(r"[a-z0-9](?:[a-z0-9.-]{0,251}[a-z0-9])?")


def policy(config, params, mode, *extra):
    return invoke(["bash", "tools/deploy/kubernetes-api-egress.sh", mode, "--context", config["context"],
                   "--namespace", params[0], "--policy", params[1], "--pod-selector", params[2], *extra],
                  180, kubeconfig=config["kubeconfig"], owner_approval=mode == "apply", keep=128 << 10)


def local(config, mode, *args):
    raw = invoke(["node", "tools/deploy/reconcile-local-api-egress.mjs", mode, *args], 420,
                 kubeconfig=config["kubeconfig"], connection_binding=config.get("connection_binding"),
                 user_bus=mode in ("install-timer", "timer-readback"), keep=32 << 10)
    data = json.loads(raw, object_pairs_hook=wizard.unique_fields)
    wizard.require(data["status"] == "PASS", INVALID)
    return data


def prepare_policy(config, fields, proof):
    namespace, name, selector = (fields[key] for key in ("namespace", "name", "selector"))
    wizard.require(NAME.fullmatch(namespace) and NAME.fullmatch(name) and
                   re.fullmatch(r"[a-zA-Z0-9][-a-zA-Z0-9._/]{0,315}=[a-zA-Z0-9][-a-zA-Z0-9._]{0,62}", selector),
                   INVALID)
    params = [namespace, name, selector]
    current = wizard.kubectl(config, "-n", namespace, "get", "networkpolicy", name, "--ignore-not-found", "-o", "json")
    if current:
        key, value = selector.split("=")
        wizard.require(current["metadata"]["labels"]["app.kubernetes.io/managed-by"] == "kodex-kubernetes-api-egress"
                       and current["spec"]["podSelector"] == {"matchLabels": {key: value}}, INVALID)
    discovery = json.loads(policy(config, params, "discover"), object_pairs_hook=wizard.unique_fields)
    hosts = [discovery["service_ip"], *discovery["endpoint_ips"]]
    wizard.require(all(ipaddress.IPv4Address(ip) for ip in hosts) and len(hosts) > 1, INVALID)
    rendered = policy(config, params, "render")
    wizard.require(0 < len(rendered) < 128 << 10, INVALID)
    policy(config, params, "validate")
    proof.update(params=params, namespaceUID=wizard.namespace_uid(config, namespace),
                 render=wizard.checksum(rendered), before=digest(current))
    return (f"{'Обновить' if current else 'Создать'} {namespace}/{name} для {selector}\n"
            f"Сервис {hosts[0]} · TCP {discovery['service_ports']}\n"
            f"Узлы {', '.join(hosts[1:])} · TCP {discovery['endpoint_ports']}")


def timer_connection(config, fields, identity):
    path = wizard.path_of(fields["kubeconfig"])
    wizard.require(path == Path.home() / ".kube/config" and path.resolve() == path and
                   wizard.checksum(wizard.read_file(path, 8 << 20, private=True)) == identity[0]["kubeconfigSHA256"],
                   INVALID)
    # Постоянное имя в службе выводится из домашнего каталога в самом CLI.
    return dict(config, connection_binding=identity[0])


def prepare_local(config, folder, fields, proof):
    with tempfile.TemporaryDirectory(dir=folder) as temp:
        path = Path(temp) / "plan.json"
        report = local(config, "plan", "--output", str(path))
        plan = wizard.read_json(path)
        wizard.require(report["phase"] == "PLAN_ONLY" and report["planSHA256"] == fingerprint(plan) and
                       plan["clusterUID"] == proof["cluster"] and plan["context"] == config["context"], INVALID)
    endpoints = {key: report[key] for key in ("endpointIPs", "endpointPorts")}
    proof.update(plan=plan, endpoints=fingerprint(endpoints), edge=[])
    details = (f"Обновить правила kodex-system ({report['policyCount']}) для готовых узлов "
               f"{', '.join(report['endpointIPs'])} · TCP {report['endpointPorts']}.")
    if proof["step"] == "reconcile":
        rules = report["policyPins"]
        wizard.require(len(rules) == report["policyCount"] and 5 <= len(rules) <= 9 and
                       [{"name": p["name"], "uid": p["uid"]} for p in rules] == plan["policies"], INVALID)
        proof["rules"] = rules
        remaining = [p["name"] for p in rules if p["before"] != p["after"]]
        details += ("\nИзменятся только правила " + ", ".join(remaining)) if remaining else "\nИзменений нет."
    if proof["step"] == "timer":
        details += ("\nВключить фоновую работу пользователя после выхода и запускать сверку "
                    "адресов API каждую минуту. Служба также запустится сразу.")
        if fields["edge"]:
            edge = wizard.path_of(fields["edge"])
            data = wizard.read_json(edge)
            wizard.require(edge.resolve() == edge and data["schema"] == "kodex.public-edge-boot-plan/v1", INVALID)
            proof["edge"] = ["--edge-plan", str(edge), "--edge-plan-sha", fingerprint(data)]
            details += f"\nДополнительно восстанавливать публичный вход по плану {edge} · {fingerprint(data)}."
    return details


def run(config, folder, proof, apply):
    step = proof["step"]
    if step == "policy":
        params = proof["params"]
        wizard.require(wizard.namespace_uid(config, params[0]) == proof["namespaceUID"], INVALID)
        if apply:
            policy(config, params, "apply", "--reviewed-render-sha256", proof["render"])
        wizard.require(wizard.checksum(policy(config, params, "render")) == proof["render"], INVALID)
        return wizard.checksum(policy(config, params, "readback"))
    pin = fingerprint(proof["plan"])
    path = folder / ("api-" + pin + ".json")
    if apply and not os.path.lexists(path):
        wizard.write_json(path, proof["plan"])
    wizard.require(wizard.read_json(path) == proof["plan"], INVALID)
    args = ["--plan", str(path), "--approved-plan-sha", pin, *proof["edge"]]
    timer = step == "timer"
    if apply:
        pins = [] if timer else ["--reviewed-policies-sha256", fingerprint(proof["rules"])]
        local(config, "install-timer" if timer else "reconcile", *args, *pins,
              "--reviewed-endpoints-sha256", proof["endpoints"])
    if not timer:
        args += ["--reviewed-endpoints-sha256", proof["endpoints"]]
    report = local(config, "timer-readback" if timer else "readback", *args)
    wizard.require(report["phase"] == ("OPERATOR_TIMER_VERIFIED" if timer else "EXACT_API_DESTINATIONS"), INVALID)
    if "rules" in proof:
        _, remaining = compare_rules(proof["rules"], report["policyPins"])
        wizard.require(remaining == 0, INVALID)
    return report


def compare_rules(reviewed, observed):
    """Сверяет весь упорядоченный набор. Только точный начальный отрезок мог быть применён."""
    changed = remaining = 0
    wizard.require(len(reviewed) == len(observed), INVALID)
    for before, now in zip(reviewed, observed):
        if before == now:
            remaining += int(before["before"] != before["after"])
            continue
        wizard.require(remaining == 0 and before["before"] != before["after"] and
                       now["resourceVersion"] != before["resourceVersion"] and
                       now == dict(before, before=before["after"], resourceVersion=now["resourceVersion"]), INVALID)
        changed += 1
    return changed, remaining


def check_remainder(config, folder, identity, proof):
    saved = folder / ("api-" + fingerprint(proof["plan"]) + ".json")
    wizard.require(wizard.read_json(saved) == proof["plan"], INVALID)
    current = dict(step="reconcile", cluster=identity[1], connection=digest(identity[0]))
    prepare_local(config, folder, {}, current)
    wizard.require(dict(current, rules=proof["rules"]) == proof, INVALID)
    changed, remaining = compare_rules(proof["rules"], current["rules"])
    if not remaining:
        run(config, folder, proof, False)
        return "VERIFIED", current, "Состояние подтверждено."
    if not changed:
        return "NOT_APPLIED", current, "Изменений нет. Заново проверьте и подтвердите план."
    return "RESUMABLE", current, (f"Изменено правил — {changed}. Осталось — {remaining}. "
                                  "Проверьте и подтвердите оставшиеся изменения.")


def execute(action, fields, approved=None):
    wizard.require(action in ACTIONS, INVALID)
    step = next(key for key, label in STEPS.items() if label == fields["step"])
    folder = workspace(fields["directory"])
    wizard.require(not folder.is_relative_to(wizard.ROOT), INVALID)
    with target(fields) as (config, identity):
        wizard.require(fields["uid"] == identity[1] and (step == "policy" or config["context"] == "k3d-kodex"), INVALID)
        if step == "timer":
            config = timer_connection(config, fields, identity)
        history = LocalHistory(folder, "api-" + step, identity[1])
        if action == "readback":
            with wizard.lock_directory(folder):
                group = history.latest()
                record = prior(folder, group) if group else None
                if not record:
                    return "В этом каталоге ещё нет попыток."
                proof = wizard.read_json(folder / (record["attempt"] + ".api.json"))
                wizard.require(record["evidence"] == witness(digest(proof)) and proof["step"] == step and
                               proof["cluster"] == identity[1], INVALID)
                if step == "reconcile" and "rules" in proof:
                    state, current, message = check_remainder(config, folder, identity, proof)
                    if record["state"] in UNRESOLVED:
                        wizard.require(reconcile(folder, group, step, state, current, evidence=digest(proof)), INVALID)
                    else:
                        wizard.require(record["state"] == state and
                                       (state == "VERIFIED" or record["proof"] == digest(current)), INVALID)
                    return message + " Попытка " + record["attempt"]
                result = run(config, folder, proof, False)
                reconcile(folder, group, step, "VERIFIED", result, evidence=digest(proof))
                return "Состояние подтверждено. Попытка " + record["attempt"]
        proof = dict(step=step, cluster=identity[1])
        if step == "reconcile":
            proof["connection"] = digest(identity[0])
        details = (prepare_policy(config, fields, proof) if step == "policy" else
                   prepare_local(config, folder, fields, proof))
        if step == "reconcile":
            group = history.latest()
            record = prior(folder, group) if group else None
            wizard.require(not record or record["state"] not in UNRESOLVED, "OPERATION_READBACK_REQUIRED")
            if record and record["state"] == "RESUMABLE":
                wizard.require(record["proof"] == digest(proof), INVALID)
                details = "Продолжение попытки " + record["attempt"] + "\n" + details
            elif record and record["state"] == "NOT_APPLIED":
                details = "Новый план после попытки " + record["attempt"] + "\n" + details
        review = Review(step, f"{config['context']} · {identity[1]}\n{details}\n{folder}", (identity, digest(proof)))
        if action == "review":
            if step == "policy" and os.environ.get("KODEX_OWNER_APPROVED") != "true":
                return details + "\nПроверка пройдена. Запись недоступна без допуска владельца."
            return review

        def apply(group):
            attempt = prior(folder, group)["attempt"]
            wizard.write_json(folder / (attempt + ".api.json"), proof)
            run(config, folder, proof, True)
            return "Применение и проверка завершены. Попытка " + attempt

        return history.perform(digest(proof), review, approved, apply, bind_remainder=step == "reconcile")


class ApiAccessPanel(OperationPanel):
    def __init__(self, parent, context, kubeconfig):
        super().__init__(parent, "Доступ к API", HINTS["policy"])
        self.field("step", "Операция", options=list(STEPS.values()))
        self.field("context", "Контекст", initial=context)
        self.field("kubeconfig", "Kubeconfig (0600)", path=True, readonly=True, initial=kubeconfig)
        self.field("uid", "Ожидаемый UID kube-system")
        self.field("directory", "Планы и журнал (0700)", path="directory", readonly=True)
        self.optional = []
        for step, key, title, opts in (
            ("policy", "namespace", "Пространство имён", dict(initial="kodex-system")),
            ("policy", "name", "Имя правила", dict(initial="control-plane-kubernetes-api-current")),
            ("policy", "selector", "Метка подов", dict(initial="app.kubernetes.io/name=control-plane")),
            ("timer", "edge", "План запуска публичного входа (необязательно)", dict(path=True)),
        ):
            row = self.page.grid_size()[1]
            self.field(key, title, **opts)
            self.optional.append((step, self.page.grid_slaves(row=row)))
        self.bind(ACTIONS, execute, HINTS["policy"])

    def invalidate(self, *_):
        step = next(key for key, name in STEPS.items() if name == self.values["step"].get())
        self.info = HINTS[step]
        for key, controls in self.optional:
            for control in controls:
                control.grid() if step == key else control.grid_remove()
        super().invalidate()
