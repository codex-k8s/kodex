"""Установка отдельного публичного входа, восстановление реле и сверка отката."""

from contextlib import ExitStack
import json
import os
from pathlib import Path
import re
import uuid

import portable_wizard as wizard
from portable_operation import (INVALID, OperationPanel, Review, Scope, digest, invoke, perform, prior,
                                reconcile, workspace)
from portable_policy import fingerprint
from portable_release_steps import target

STEPS = {"bootstrap": "Подготовить Traefik", "plan": "Создать план входа", "apply": "Установить вход",
         "recover": "Запустить прежние сокеты", "rollback": "Удалить установленный вход",
         "peer-plan": "Спланировать смену адресов", "rebind": "Сменить адреса реле",
         "boot-plan": "Спланировать запуск после перезагрузки", "boot": "Настроить запуск после перезагрузки",
         "reconcile": "Восстановить реле после перезагрузки"}
ACTIONS = {"review": "Проверить", "apply": "Выполнить…", "readback": "Сверить результат"}
PLANS = ("plan", "peer-plan", "boot-plan")
RELEASE = ("apply", "recover", "rollback")
BOOT = ("boot", "reconcile")
INFO = ("Для этапов одного входа используйте тот же личный каталог. После сбоя сверьте этап до повтора. "
        "Сверка ресурсов не подтверждает доступность публичного HTTPS или входа через SSO.")
HINTS = {"plan": "Создаётся каталог edge с планом и ресурсами. Для последующей смены адресов укажите узел k3d.",
         "peer-plan": "Нужны исходный план установки через узел k3d и журнал успешного применения.",
         "boot-plan": "Выберите каталог с согласованным планом смены адресов.",
         "bootstrap": "Используйте контекст внешнего входа. Могут потребоваться изменения CRD и перезапуск Traefik."}
WARNINGS = {"apply": "Создать шесть ресурсов, установить две службы и включить два сокета.",
            "recover": "Запустить прежние сокеты без замены ресурсов.",
            "rollback": "Удалить ресурсы входа и системные службы из журнала установки.",
            "rebind": "Обновить разрешённые адреса, остановить реле и перезапустить сокеты.",
            "boot": "Заменить параметры запуска реле, включить и перезапустить сокеты.",
            "reconcile": "Сверить текущие адреса узлов прежней сети и восстановить сокеты."}
PHASES = {"release": "EDGE_RESOURCES_ONLY", "rebind": "EXACT_PEERS_AND_SOCKETS",
          "boot-recovery": "BOOT_ORDER_AND_SOCKET_READBACK"}


def cli(config, tool, args):
    if tool in ("plan", "release", "rebind"):
        args = [*args, "--source-kubeconfig-snapshot", config["source_snapshot"],
                "--source-connection-sha256", config["source_pin"]]
    raw = invoke(["node", f"infra/public-ingress/edge-{tool}.mjs", *map(str, args)], 1100,
                 kubeconfig=config["kubeconfig"], keep=16384)
    report = json.loads(raw, object_pairs_hook=wizard.unique_fields)
    wizard.require(report["status"] == "PASS", INVALID)
    return report


def bootstrap(action, folder, config, identity, fields, approved):
    args = ["bash", "infra/public-ingress/bootstrap.sh", "--context", config["context"],
            "--namespace", fields["namespace"], "--deployment", fields["deployment"], "--cluster-role", fields["role"]]

    def run(mode, *extra):
        return invoke([*args, "--mode", mode, *extra], 600, kubeconfig=config["kubeconfig"])

    def preflight():
        return json.loads(run("preflight").splitlines()[0], object_pairs_hook=wizard.unique_fields)

    check = preflight()
    key = digest([args, check["role"]["uid"], check["deployment"]["uid"]])
    group = Scope("edge-bootstrap", identity[1], key)
    if action == "readback":
        with wizard.lock_directory(folder):
            run("readback")
            reconcile(folder, group, "bootstrap", "VERIFIED", check, evidence=key)
            return "Права, объекты CRD и настройка Traefik проверены."
    details = (f"{config['context']} · {identity[1]}\nУстановить CRD Traefik, разрешить чтение ресурсов и ConfigMap "
               f"роли {fields['role']} · {check['role']['uid']}.\n"
               f"Включить обработку CRD для {fields['namespace']}/{fields['deployment']} · "
               f"{check['deployment']['uid']}. Возможен перезапуск.")
    review = Review("bootstrap", details, (identity, str(folder), key, check["pin"]))
    if action == "review":
        return review

    def apply():
        run("apply", "--reviewed-state-sha256", check["pin"])
        fresh = preflight()
        wizard.require(all(fresh[k]["uid"] == check[k]["uid"] for k in ("deployment", "role")), INVALID)
        run("readback")
        return "Traefik подготовлен. Права и обработка CRD подтверждены."

    return perform(folder, group, review, approved, apply, evidence=key)


def private_path(value, default):
    path = wizard.path_of(value) if value else default
    wizard.require(path is not None and path.resolve() == path, INVALID)
    return path


def load(path):
    raw = wizard.read_file(path, 1 << 20, private=True)
    return json.loads(raw, object_pairs_hook=wizard.unique_fields)


def configuration(folder, fields, step):
    source = private_path(fields["plan"] if step in (*RELEASE, "peer-plan") else "", folder / "edge/plan.json")
    journal = private_path(fields["journal"] if step in ("recover", "rollback", "peer-plan") else "",
                           folder / "apply.jsonl")
    peers = private_path(fields["peers"] if step in ("boot-plan", "rebind") else "", folder / "peers.json")
    boot = private_path(fields["boot"] if step in BOOT else "", folder / "boot.json")
    if step in BOOT:
        peers = private_path(load(boot)["peerPlan"], None)
    if step in (*BOOT, "boot-plan", "rebind"):
        data = load(peers)
        source, journal = private_path(data["sourcePlan"], None), private_path(data["sourceJournal"], None)
    return source, journal, peers, boot


def generate(config, fields, step, paths, source, identities):
    root, journal, peers, boot = paths
    if step == "plan":
        params = ["--config", wizard.path_of(fields["config"]), "--context", fields["entry"],
                  "--kodex-context", fields["context"], "--kodex-kubeconfig", source,
                  "--output", root.parent, "--cluster-pair-sha256", fingerprint(identities[:2])]
        if fields["node"]:
            params.extend(["--edge-node", fields["node"]])
        output = root
        report = cli(config, "plan", params)
    elif step == "peer-plan":
        output = peers
        report = cli(config, "rebind", ["plan", "--source-plan", root, "--source-journal", journal, "--output", peers])
    else:
        output = boot
        report = cli(config, "boot-recovery", ["plan", "--peer-plan", peers, "--output", boot])
    pin = fingerprint(load(output))
    wizard.require(report["phase"] == "PLAN_ONLY" and report["planSHA256"] == pin, INVALID)
    check_source(load(root), fields, source, identities)
    return f"План сохранён · {output}\nSHA-256 {pin}\nПроверьте следующий этап перед применением."


def check_source(plan, fields, source, identities):
    wizard.require(plan["schema"] == "kodex.public-edge-plan/v2" and plan["context"] == fields["entry"] and
                   plan["clusterUID"] == identities[0] and plan["source"]["clusterUID"] == identities[1] and
                   plan["source"]["context"] == fields["context"] and plan["source"]["kubeconfig"] == str(source) and
                   identities[0] != identities[1], INVALID)


def transition(action, step, fields, folder, config, identities, paths, source, approved):
    root, journal, peers, boot = paths
    plan = load(root)
    check_source(plan, fields, source, identities)
    if step in RELEASE:
        tool, mode, path = "release", step, root
    elif step == "rebind":
        tool, mode, path = "rebind", "apply", peers
    else:
        tool, mode, path = "boot-recovery", "apply" if step == "boot" else "reconcile", boot
    data = load(path)
    pin = fingerprint(data)
    if step not in RELEASE:
        peer = load(peers)
        wizard.require(peer["sourceSHA256"] == fingerprint(plan), INVALID)
        if step in BOOT:
            wizard.require(data["peerPlanSHA256"] == fingerprint(peer), INVALID)
    group = Scope("edge-" + step, identities[0], pin)

    def invoke_phase(check):
        phase = ("rollback-readback" if step == "rollback" else "readback") if check else mode
        output = journal if phase == "apply" and tool == "release" else folder / f"{step}-{uuid.uuid4().hex}.jsonl"
        params = [phase, "--plan", path, "--output", output]
        if tool == "release":
            params.extend(["--context", fields["entry"]])
            if phase != "apply":
                params.extend(["--journal", journal])
        if not check:
            params.extend(["--approved-plan-sha", pin])
        result = cli(config, tool, params)
        wizard.require(result["phase"] == ("EDGE_REMOVED" if step == "rollback" else PHASES[tool]), INVALID)
        return result

    if action == "readback":
        with wizard.lock_directory(folder):
            result = invoke_phase(True)
            reconcile(folder, group, step, "VERIFIED", result, evidence=pin)
            return "Состояние ресурсов подтверждено. Публичный HTTPS и SSO проверяются отдельно."
    journal_pin = ""
    if step == "apply":
        wizard.require(not os.path.lexists(journal), INVALID)
    else:
        journal_pin = wizard.checksum(wizard.read_file(journal, 1 << 20, private=True))
    settings = plan["config"]
    hosts = [settings["platformHost"], settings["oidcHost"]]
    addresses = [peer["peerIP"] for peer in load(peers)["peers"]] if step not in RELEASE else settings["allowedPeers"]
    details = (f"{WARNINGS[step]}\n{fields['entry']} · {identities[0]}\nKodex · {identities[1]}\n"
               f"{', '.join(hosts)} · {settings['namespace']}\n"
               f"Реле {settings['bridgeIP']} · {settings['relayPorts']} → {settings['backendIP']}\n"
               f"Адреса плана {', '.join(addresses)}\nПлан {pin}")
    review = Review(step, details, (identities, paths, journal_pin, pin, str(folder)))
    if action == "review":
        return review

    def apply():
        invoke_phase(False)
        return "Этап завершён. Публичный HTTPS и SSO проверяются отдельно."

    def validate():
        if step in ("apply", "rollback"):
            wizard.require(not prior(folder, group), "OPERATION_READBACK_REQUIRED")

    return perform(folder, group, review, approved, apply, evidence=pin, validate=validate)


def execute(action, fields, approved=None):
    wizard.require(action in ACTIONS, INVALID)
    step = next(key for key, name in STEPS.items() if name == fields["step"])
    folder = workspace(fields["directory"])
    wizard.require(not folder.is_relative_to(wizard.ROOT), INVALID)
    entry = fields["entry"]
    wizard.require(wizard.CONTEXT_NAME.fullmatch(entry) and not re.search("prod", entry, re.I) and
                   wizard.UID.fullmatch(fields["edgeuid"]), INVALID)
    with ExitStack() as stack:
        entry_fields = dict(context=entry, kubeconfig=fields["edgeconfig"])
        if step == "bootstrap":
            config, identity = stack.enter_context(target(entry_fields))
            wizard.require(identity[1] == fields["edgeuid"], INVALID)
            return bootstrap(action, folder, config, identity, fields, approved)
        paths = configuration(folder, fields, step)
        source = private_path(fields["kubeconfig"], None)
        config, identity = stack.enter_context(target(fields))
        wizard.require(identity[1] == fields["uid"] and fields["edgeuid"] != identity[1], INVALID)
        node = fields["node"] if step == "plan" else load(paths[0]).get("edgeNode", {}).get("name")
        source_snapshot = config["kubeconfig"]
        hashes = identity[0]
        source_pin = fingerprint([str(source), fields["context"], hashes["kubeconfigSHA256"],
                                  hashes["resolvedKubeconfigSHA256"]])
        edge_identity = None
        if not node:
            config, edge_identity = stack.enter_context(target(entry_fields))
            wizard.require(edge_identity[1] == fields["edgeuid"], INVALID)
        config = config | dict(source_snapshot=source_snapshot, source_pin=source_pin)
        identities = (fields["edgeuid"], identity[1], identity, edge_identity)
        if step in PLANS:
            wizard.require(action == "review", INVALID)
            with wizard.lock_directory(folder):
                return generate(config, fields, step, paths, source, identities)
        return transition(action, step, fields, folder, config, identities, paths, source, approved)


class PublicEdgePanel(OperationPanel):
    def __init__(self, parent, context, kubeconfig):
        super().__init__(parent, "Публичный вход", HINTS["bootstrap"])
        self.field("step", "Этап", options=list(STEPS.values()))
        self.field("directory", "Планы и журналы (0700)", path="directory", readonly=True)
        self.field("entry", "Контекст входа")
        self.field("edgeuid", "UID kube-system входа")
        self.optional = []

        def add(steps, key, label, **options):
            row = self.page.grid_size()[1]
            self.field(key, label, **options)
            self.optional.append((steps, self.page.grid_slaves(row=row)))

        add(("bootstrap", "plan", *RELEASE), "edgeconfig", "Kubeconfig входа (без узла)", path=True, readonly=True)
        for key, label, default in (("namespace", "Пространство имён", "kube-system"),
                                    ("deployment", "Контроллер", "traefik"),
                                    ("role", "Роль кластера", "traefik")):
            add(("bootstrap",), key, label, initial=default)
        common = set(STEPS) - {"bootstrap"}
        add(common, "context", "Контекст Kodex", initial=context)
        add(common, "kubeconfig", "Kubeconfig Kodex (0600)", path=True, readonly=True, initial=kubeconfig)
        add(common, "uid", "UID kube-system Kodex")
        add(("plan",), "config", "Параметры входа (JSON, 0600)", path=True, readonly=True)
        add(("plan",), "node", "Узел k3d (если используется)")
        add((*RELEASE, "peer-plan"), "plan", "Другой план входа", path=True)
        add(("recover", "rollback", "peer-plan"), "journal", "Другой журнал установки", path=True)
        add(("boot-plan", "rebind"), "peers", "Другой план адресов", path=True)
        add(BOOT, "boot", "Другой план запуска", path=True)
        self.bind(ACTIONS, execute, INFO)

    def invalidate(self, *_):
        step = next(key for key, title in STEPS.items() if title == self.values["step"].get())
        self.info = HINTS.get(step, INFO)
        for steps, controls in self.optional:
            for control in controls:
                control.grid() if step in steps else control.grid_remove()
        self.action_buttons["review"].configure(text="Создать план" if step in PLANS else "Проверить")
        for key in ("apply", "readback"):
            button = self.action_buttons[key]
            if step in PLANS:
                button.pack_forget()
            elif not button.winfo_manager():
                button.pack(side="left", padx=3)
        super().invalidate()
