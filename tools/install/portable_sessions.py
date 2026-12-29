"""Смена хранилища сеансов и билетов во время недоступности Control Center."""

import json
from pathlib import Path
import re
import tempfile
import uuid

import portable_wizard as wizard
from portable_operation import (
    INVALID, OperationPanel, Pending, Review, Scope, invoke, perform, prior, receipt, reconcile, witness, workspace,
)
from portable_release_steps import fingerprint, target

INTRO = ("Обеспечьте запасной вход. Смена хранилища потребует повторного входа. Для сверки "
         "после обрыва выберите ту же операцию, каталог и сохранённый файл проверки.")
STEPS = {"install": "Создать хранилище на стенде", "fresh": "Создать хранилище в новом локальном кластере",
         "cookies": "Разрешить передачу cookies прокси", "cutover": "Перевести прокси на хранилище",
         "backup": "Записать закрытую копию сеансов", "window": "Ограничить срок прежних билетов WebSocket",
         "retire": "Окончательно отключить прежние билеты WebSocket"}
ACTIONS = {"review": "Проверить изменения", "apply": "Выполнить…", "readback": "Сверить по файлу"}
CONFIRM = {"install": "INSTALL-STAGING-PROXY-SESSION-STORE", "fresh": "INSTALL-LOCAL-FRESH-PROXY-SESSION-STORE",
           "backup": "BACKUP-STAGING-PROXY-SESSIONS", "cutover": "CUTOVER-STAGING-PROXY-SESSIONS-REAUTH",
           "cookies": "PROPAGATE-STAGING-PROXY-SESSION-COOKIES", "window": "WS_TICKET_TRANSITION",
           "retire": "WS_TICKET_TRANSITION"}
INSTALL = ("install", "fresh")
SOCKET = ("window", "retire")
NAMESPACE = "kodex-system"
POD = "proxy-session-store-0"
DEPLOYMENTS = {"cutover": "oauth2-control-center", "window": "control-api-gateway", "retire": "control-api-gateway"}
LIMIT = 4 << 20


def run(config, step, mode, *args):
    tool = ("websocket-transition" if step in SOCKET else
            "proxy-session-cookies" if step == "cookies" else "proxy-session-store")
    argv = ["node", str(wizard.ROOT / "tools/release" / (tool + ".mjs"))]
    if mode:
        argv.append(mode)
    argv.extend(("--context", config["context"], *args))
    raw = invoke(argv, 600, kubeconfig=config["kubeconfig"], keep=LIMIT)
    return json.loads(raw, object_pairs_hook=wizard.unique_fields) if raw else {}


def extra(step, cluster, namespace):
    if step != "fresh":
        return ()
    return ("--local-fresh-cluster-uid", cluster, "--local-fresh-namespace-uid", namespace)


def uid(value):
    wizard.require(isinstance(value, str) and wizard.UID.fullmatch(value), INVALID)
    return value


def preview(config, fields, path, step, cluster, namespace):
    flags = extra(step, cluster, namespace)
    if step == "backup":
        pod = wizard.kubectl(config, "get", "pod", POD, "-n", NAMESPACE, "-o", "json")
        wizard.require(any(c["type"] == "Ready" and c["status"] == "True" for c in pod["status"]["conditions"]), INVALID)
        plan = dict(uid=uid(pod["metadata"]["uid"]), version=pod["metadata"]["resourceVersion"])
        return dict(planSHA256=fingerprint(plan), uid=plan["uid"]), "Закрытая копия RDB. Возврат старых сеансов запрещён."
    if step in SOCKET:
        until = "retire" if step == "retire" else fields["until"]
        wizard.require(step == "retire" or re.fullmatch(r"\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ", until), INVALID)
        plan = run(config, step, "", "--until", until, "--reviewed-plan-sha256", "inspect")
        wizard.require(plan["status"] == "PLANNED" and plan["retirement"] == (step == "retire")
                       and plan["until"] == (None if step == "retire" else until)
                       and wizard.HEX.fullmatch(plan["planSHA256"]) and wizard.HEX.fullmatch(plan["afterSpecSHA256"]), INVALID)
        return dict(planSHA256=plan["planSHA256"], uid=uid(plan["uid"]), after=plan["afterSpecSHA256"], until=until), (
            "Отключение необратимо." if step == "retire" else "Билеты прежней версии действуют до " + until)
    mode = "plan-install" if step in INSTALL else "plan-cutover" if step == "cutover" else "plan"
    result = run(config, step, mode, *flags, "--output", str(path))
    plan = json.loads(wizard.read_file(path, LIMIT, private=True), object_pairs_hook=wizard.unique_fields)
    stamp = fingerprint(plan)
    wizard.require(result["status"] == "PLANNED" and plan["version"] == 1, INVALID)
    if step != "cookies":
        wizard.require(result["planSHA256"] == stamp and plan["clusterUID"] == cluster and
                       plan["namespaceUID"] == namespace and plan["context"] == config["context"], INVALID)
    if step in INSTALL:
        items = [row["kind"] + "/" + row["name"] for row in plan["targets"]]
        wizard.require(items and all(re.fullmatch(r"[a-zA-Z]+/[a-z0-9.-]+", item) for item in items), INVALID)
        return dict(planSHA256=stamp, items=items), "Будут созданы " + ", ".join(items)
    wizard.require(wizard.HEX.fullmatch(plan["afterSpecSHA256"]), INVALID)
    return dict(planSHA256=stamp, uid=uid(plan["uid"]), after=plan["afterSpecSHA256"]), (
        "Потребуется повторный вход всех пользователей." if step == "cutover" else
        "Изменится передача cookies от прокси. Сеансы сохранятся.")


def records(path):
    rows = [json.loads(line, object_pairs_hook=wizard.unique_fields) for line in
            wizard.read_file(path, LIMIT, private=True).splitlines()]
    wizard.require(rows, INVALID)
    return rows


def check(config, step, info, journal, backup):
    cluster, namespace = info["cluster"], info["namespace"]
    if step in INSTALL or step == "backup":
        rows = records(journal)
        wizard.require(all(row["clusterUID"] == cluster and row["namespaceUID"] == namespace and
                           row["context"] == config["context"] for row in rows), INVALID)
        if step == "backup":
            data = wizard.read_file(backup, 256 << 20, private=True)
            wizard.require(rows[-1]["status"] == "PASS" and rows[-1]["podUID"] == info["uid"] and
                           len(data) == rows[-1]["bytes"] and data.startswith(b"REDIS") and
                           wizard.checksum(data) == rows[-1]["sha256"], INVALID)
            return "Проверена закрытая копия " + backup.name
        wizard.require(rows[0]["planSHA256"] == info["planSHA256"], INVALID)
        created = {row["kind"] + "/" + row["name"]: uid(row["uid"]) for row in rows if row["status"] == "CREATED"}
        wizard.require(set(created) == set(info["items"]), INVALID)
        result = run(config, step, "readback", *extra(step, cluster, namespace))
        observed = {row["kind"] + "/" + row["name"]: row["uid"] for row in result["dependencies"]}
        observed["Secret/proxy-session-store-auth-v1"] = result["secretUID"]
        wizard.require(result["status"] == "READY" and result["clusterUID"] == cluster and
                       result["namespaceUID"] == namespace and created == observed and
                       observed["StatefulSet/proxy-session-store"] == result["storeUID"], INVALID)
        return "Готовность и UID компонентов хранилища подтверждены."
    kind, name = (("middleware", "oauth2-control-center-auth") if step == "cookies" else
                  ("deployment", DEPLOYMENTS[step]))
    value = wizard.kubectl(config, "get", kind, name, "-n", NAMESPACE, "-o", "json")
    meta = value["metadata"]
    wizard.require(meta["uid"] == info["uid"] and fingerprint(value["spec"]) == info["after"], INVALID)
    if step == "cookies":
        return "Правила передачи cookies подтверждены."
    if step == "retire":
        wizard.require(meta["annotations"]["kodex.dev/ws-v1-retired"] == "true", INVALID)
    status = value["status"]
    wizard.require(status["observedGeneration"] >= meta["generation"] and
                   status["availableReplicas"] == status["updatedReplicas"] == status["replicas"] ==
                   value["spec"]["replicas"] > 0, INVALID)
    return "Проверены версия и готовность всех реплик. Сверьте вход отдельной учётной записью."


def execute(action, fields, approved=None):
    wizard.require(action in ACTIONS, INVALID)
    step = next(key for key, title in STEPS.items() if title == fields["step"])
    folder = workspace(fields["directory"])
    with target(fields) as (config, identity), tempfile.TemporaryDirectory() as private:
        cluster = identity[1]
        meta = wizard.kubectl(config, "get", "namespace", NAMESPACE, "-o", "json")["metadata"]
        namespace = uid(meta["uid"])
        if step != "fresh":
            wizard.require(meta.get("labels", {}).get("kodex.dev/environment") == "staging", INVALID)
        prefix = "sessions-" + step + "-"
        path = Path(private) / "plan.json"
        if action == "readback":
            review_path = wizard.path_of(fields["review_file"])
            wizard.require(review_path.parent == folder and review_path.name.endswith(".review.json"), INVALID)
            name = review_path.name.removesuffix(".review.json")
            info = wizard.read_json(review_path)
            wizard.require(info["cluster"] == cluster and info["namespace"] == namespace, INVALID)
        else:
            name = approved.binding[-1] if approved else prefix + uuid.uuid4().hex
            info, detail = preview(config, fields, path, step, cluster, namespace)
            info.update(cluster=cluster, namespace=namespace)
        wizard.require(re.fullmatch(prefix + "[0-9a-f]{32}", name), INVALID)
        review_path = folder / (name + ".review.json")
        journal, backup = folder / (name + ".jsonl"), folder / (name + ".rdb")
        group = Scope("sessions-" + step, cluster, fingerprint(info))
        if action == "readback":
            with wizard.lock_directory(folder):
                record = prior(folder, group)
                wizard.require(record and record["evidence"] == witness(review_path), INVALID)
                message = check(config, step, info, journal, backup)
                reconcile(folder, group, step, "VERIFIED", info, evidence=review_path)
                return message + "\n" + receipt(folder, group, STEPS)
        summary = (f"{STEPS[step]}\n{config['context']} · {cluster} · {NAMESPACE} · {namespace}\n{detail}\n"
                   f"SHA-256 · {info['planSHA256']}\nФайл проверки · {review_path.name}")
        if "uid" in info:
            summary += "\nUID объекта · " + info["uid"]
        plan = Review(step, summary, (identity, info, folder, folder.stat().st_ino, name))
        if action == "review":
            return plan

        def apply():
            wizard.write_json(review_path, info)
            confirm = ("--confirm", CONFIRM[step])
            if step in SOCKET:
                result = run(config, step, "", "--until", info["until"], "--reviewed-plan-sha256", info["planSHA256"], *confirm)
                wizard.require(result["status"] == "PASS", INVALID)
            else:
                mode = "install" if step in INSTALL else "apply" if step == "cookies" else step
                flags = (("--output", str(backup), "--backup-pod-uid", info["uid"]) if step == "backup"
                         else ("--plan", str(path)))
                run(config, step, mode, *flags, *extra(step, cluster, namespace), "--evidence", str(journal), *confirm)
                if step in INSTALL or step == "cutover":
                    terminal = records(journal)[-1]
                    wizard.require(terminal["status"] == ("INSTALLED" if step in INSTALL else "APPLIED"), INVALID)
                    return Pending("Изменения внесены. Готовность ещё не проверена. Сверьте по файлу " + review_path.name)
            return check(config, step, info, journal, backup)

        def validate():
            wizard.require(wizard.namespace_uid(config, "kube-system") == cluster and
                           wizard.namespace_uid(config, NAMESPACE) == namespace, INVALID)
        return perform(folder, group, plan, approved, apply, evidence=review_path, validate=validate)


class SessionPanel(OperationPanel):
    def __init__(self, parent, context, kubeconfig):
        super().__init__(parent, "Сеансы и вход", INTRO)
        self.field("step", "Операция", options=list(STEPS.values()))
        self.field("directory", "Личный каталог (0700)", path="directory", readonly=True)
        self.field("context", "Контекст", initial=context)
        self.field("kubeconfig", "Kubeconfig (0600)", path=True, readonly=True, initial=kubeconfig)
        self.field("until", "Срок окна в UTC (ГГГГ-ММ-ДДTчч:мм:ссZ)")
        self.field("review_file", "Файл проверки для сверки", path=True, readonly=True)
        self.bind(ACTIONS, execute, INTRO)
