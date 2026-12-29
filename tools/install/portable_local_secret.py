"""Адресное обслуживание одноразовой установки, без чтения содержимого Secret."""

import json
from pathlib import Path
import re
import tempfile

import portable_wizard as wizard
from portable_operation import (INVALID, OperationPanel, Pending, Review, digest, invoke, prior,
                                receipt, reconcile, witness, workspace)
from portable_release_steps import target
from portable_local_history import LocalHistory

STEPS = {"orphan": "Удалить неиспользуемый Secret", "reset": "Сбросить локальные данные"}
ACTIONS = {"review": "Проверить", "apply": "Выполнить…", "readback": "Сверить результат"}
HINT = ("Только одноразовый стенд с системным маркером и доступом sudo. Укажите имя объекта для удаления "
        "одного Secret. Для сброса удаляются целые пространства имён. Сохраните каталог для сверки.")
TARGETS = ("kodex-runtime", "kodex-system")


def cli(config, source, mode, *args):
    return invoke(["bash", "tools/dev/runtime-secret-maintenance.sh", "--context", config["context"],
                   "--expected-sha", source, "--mode", mode, *args], 240,
                  kubeconfig=config["kubeconfig"], keep=256 << 10)


def read_plan(path):
    raw = wizard.read_file(path, 64 << 10, private=True)
    data = json.loads(raw, object_pairs_hook=wizard.unique_fields)
    anchor = digest([data[key] for key in ("version", "source", "tree", "snapshot")])
    return data, anchor, wizard.checksum(raw)


def prepare(config, identity, step, name, plan):
    _, cluster, source = identity
    if step == "reset":
        raw = cli(config, source, "reset", "--inspect")
        pins = json.loads(raw.splitlines()[0], object_pairs_hook=wizard.unique_fields)
        wizard.require(pins["kube-system"] == cluster and pins["identity"] and pins["kodex-system"], INVALID)
        rows = [f"{key} · {pins[key]}" for key in TARGETS if key in pins]
        details = ("Необратимо удалить все данные в пространствах имён\n" + "\n".join(rows) +
                   f"\nОстальные пространства имён сохраняются ({len(pins) - len(rows)}).")
        return pins, digest(pins), digest(pins), details
    wizard.require(re.fullmatch(r"[a-z0-9][a-z0-9.-]{0,252}", name), INVALID)
    cli(config, source, "plan", "--secret-name", name, "--plan-file", str(plan))
    data, anchor, checksum = read_plan(plan)
    snapshot = data["snapshot"]
    secret = snapshot["secret"]
    wizard.require(data["source"] == source and data["state"] == "PLANNED" and not data["restored"] and
                   snapshot["cluster"]["clusterUID"] == cluster and secret["name"] == name, INVALID)
    details = (f"Удалить kodex-runtime/{name}\nUID {secret['uid']} · версия {secret['resourceVersion']}\n"
               f"На время проверки остановится secret-broker. Будут восстановлены реплики ({snapshot['writer']['replicas']}).")
    return None, anchor, checksum, details


def verify(config, identity, folder, group):
    record = prior(folder, group)
    if not record:
        return receipt(folder, group, STEPS)
    step = record["action"]
    path = folder / (record["attempt"] + ".maintenance.json")
    resolution = "VERIFIED"
    if step == "reset":
        pins = wizard.read_json(path)
        anchor = digest(pins)
        proof = {item["metadata"]["name"]: item["metadata"]["uid"]
                 for item in wizard.kubectl(config, "get", "namespaces", "-o", "json")["items"]}
        wizard.require(all(proof.get(key) == value for key, value in pins.items() if key not in TARGETS), INVALID)
        if "kodex-runtime" in pins and "kodex-runtime" not in proof and "kodex-system" in proof:
            # Вторая цель должна совпасть с прежним планом вплоть до версии, включая все сохранённые UID.
            remaining = prepare(config, identity, "reset", "", None)[0]
            wizard.require(remaining == {key: value for key, value in pins.items() if key != "kodex-runtime"}, INVALID)
            resolution = "RESUMABLE"
            result = "Удалено только kodex-runtime. Заново проверьте и подтвердите сброс оставшегося kodex-system."
        else:
            wizard.require(not any(key in proof for key in TARGETS), INVALID)
            result = "Пространства имён удалены. UID сохранённых пространств совпадают."
    else:
        data, anchor, checksum = read_plan(path)
        wizard.require(step == "orphan" and data["source"] == identity[2], INVALID)
        proof = checksum
        result = "Удаление Secret подтверждено. Исходные реплики secret-broker доступны."
    wizard.require(record["evidence"] == witness(anchor), INVALID)
    if step == "orphan":
        raw = cli(config, identity[2], "apply", "--inspect", "--reviewed-sha256", checksum, "--plan-file", str(path))
        if data["state"] in ("PLANNED", "PAUSE_UNKNOWN", "PAUSED"):
            wizard.require(raw.startswith(b"Runtime secret deletion was not attempted\n"), INVALID)
            resolution = "NOT_APPLIED"
            result = "Удаление не начиналось. Исходные реплики восстановлены. Заново проверьте план."
        else:
            wizard.require(data["state"] in ("DELETE_UNKNOWN", "DELETED", "COMPLETE"), INVALID)
    reconcile(folder, group, step, resolution, proof, evidence=anchor)
    return result + "\nПопытка " + record["attempt"]


def execute(action, fields, approved=None):
    wizard.require(action in ACTIONS, INVALID)
    folder = workspace(fields["directory"])
    wizard.require(not folder.is_relative_to(Path(wizard.ROOT)), INVALID)
    with target(fields) as (config, identity):
        history = LocalHistory(folder, "local-maintenance", identity[1])
        if action == "readback":
            with wizard.lock_directory(folder):
                group = history.latest()
                if group is None:
                    return "В этом каталоге ещё нет попыток."
                try:
                    return verify(config, identity, folder, group)
                except (wizard.Rejected, OSError):
                    return receipt(folder, group, STEPS) + "\nСверка не завершена. Проверьте доступ и состояние служб."
        step = next(key for key, title in STEPS.items() if fields["step"] == title)
        with tempfile.TemporaryDirectory(dir=folder) as temp:
            plan = Path(temp) / "plan.json"
            pins, anchor, checksum, details = prepare(config, identity, step, fields["name"], plan)
            review = Review(step, f"{config['context']} · {identity[1]}\n{details}",
                            (str(folder), identity, anchor, checksum))
            if action == "review":
                return review

            def apply(group):
                path = folder / (prior(folder, group)["attempt"] + ".maintenance.json")
                if step == "reset":
                    wizard.write_json(path, pins)
                    cli(config, identity[2], "reset", "--reviewed-sha256", checksum,
                        "--confirm", "DELETE-KODEX-LOCAL-DATA")
                else:
                    plan.rename(path)
                    wizard.sync_directory(folder)
                    cli(config, identity[2], "apply", "--reviewed-sha256", checksum, "--plan-file", str(path))
                return Pending("Исполнитель завершил операцию. Нажмите «Сверить результат» для проверки состояния.")

            return history.perform(anchor, review, approved, apply)


class LocalSecretPanel(OperationPanel):
    def __init__(self, parent, context, kubeconfig):
        super().__init__(parent, "Локальные данные", HINT)
        self.field("step", "Операция", options=list(STEPS.values()))
        self.field("context", "Контекст", initial=context)
        self.field("kubeconfig", "Kubeconfig (0600)", path=True, readonly=True, initial=kubeconfig)
        self.field("directory", "Личный каталог (0700)", path="directory", readonly=True)
        self.field("name", "Имя Secret (для одного объекта)")
        self.bind(ACTIONS, execute, HINT)
