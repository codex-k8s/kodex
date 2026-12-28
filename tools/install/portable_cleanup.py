"""Адресная очистка отдельной установки k3d по инвентаризации, плану и журналу исполнителя."""

from dataclasses import dataclass
import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import sys
import tempfile

import portable_wizard as wizard
from portable_operation import INVALID, OperationPanel, Review, Scope, digest, invoke, perform, prior, receipt, reconcile, workspace
from portable_release_steps import target

STEPS = {"inventory": "Инвентаризация и план", "admission": "Остановить допуск", "producers": "Остановить создание заданий",
         "workloads": "Удалить службы и задания", "pods": "Удалить Pod", "storage": "Стереть данные локальных томов",
         "claims": "Удалить заявки на тома", "objects": "Удалить остальные объекты",
         "namespaces": "Удалить пространства имён", "image-plan": "Установить проверяющую программу на узлы",
         "images": "Удалить неиспользуемые образы"}
ACTIONS = {"review": "Проверить", "apply": "Выполнить…", "readback": "Сверить результат"}
INTRO = ("Только отдельный k3d-кластер и согласованное полное удаление. Начните с инвентаризации в новом каталоге. "
         "Сверьте UID kube-system по независимой записи. Для каждого этапа заново проверьте список.")
DEV = wizard.ROOT / "tools/dev"
LIMIT = 16 << 20


@dataclass(frozen=True)
class Plan(Review):
    rows: tuple


def call(name, *args):
    raw = invoke([sys.executable, "-B", str(DEV / f"installation_{name}.py"), *map(str, args)], 1100, keep=16384)
    return json.loads(raw, object_pairs_hook=wizard.unique_fields)


def read(path, signed=False):
    raw = wizard.read_file(path, LIMIT, private=True)
    data = json.loads(raw, object_pairs_hook=wizard.unique_fields)
    if signed:
        wizard.require(data["digest"] == digest({k: v for k, v in data.items() if k != "digest"}), INVALID)
    return data, wizard.checksum(raw)


def collect(config, identity, folder, preserve, client):
    inventory, plan = folder / "inventory.json", folder / "cleanup.json"
    wizard.require(not os.path.lexists(inventory) and not os.path.lexists(plan), INVALID)
    summary = call("inventory", *client, "--with-k3d-storage", "--output", inventory)
    snapshot, checksum = read(inventory)
    wizard.require(summary["status"] == snapshot["status"] == "COMPLETE" and snapshot["clusterUID"] == identity[1], INVALID)
    options = [arg for node in snapshot["nodes"] for arg in ("--node-uid", node["uid"])]
    options.extend(arg for name in preserve for arg in ("--preserve-namespace", name))
    result = call("cleanup", "--inventory", inventory, "--inventory-sha256", checksum,
                  "--context", config["context"], "--cluster-uid", identity[1], *options, "--output", plan)
    data, _ = read(plan, True)
    wizard.require(result["digest"] == data["digest"] and data["sourceSHA"] == identity[2], INVALID)
    message = ("Принадлежность подтверждена." if data["status"] == "OWNERSHIP_CLASSIFIED"
               else "Удаление заблокировано. Проверьте разделы unresolved, shared и unprovenNamespaces в cleanup.json.")
    return (f"{message}\nUID кластера {identity[1]}. Узлов {len(snapshot['nodes'])}. "
            f"Кандидатов {result['candidates']}, томов {result['volumes']}. "
            f"План cleanup.json · {result['digest']}. Изменения в кластере не выполнялись.")


def build_helper(destination):
    env = {key: os.environ[key] for key in ("HOME", "PATH", "GOPATH", "GOMODCACHE", "GOCACHE", "GOTMPDIR", "TMPDIR")
           if key in os.environ}
    env.update(GOENV="off", GOWORK="off", GOTOOLCHAIN="local", GOPROXY="off", CGO_ENABLED="0", GOMAXPROCS="4")
    subprocess.run(["go", "build", "-mod=readonly", "-buildvcs=true", "-p=3", "-o", str(destination), "."],
                   cwd=DEV / "installation-runtime", stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL,
                   stderr=subprocess.DEVNULL, env=env, timeout=220, check=True, umask=0o077)
    return wizard.checksum(wizard.read_file(destination, 32 << 20, private=True))


def line(*parts):
    wizard.require(all(isinstance(x, str) and x.isascii() and x.isprintable() and len(x) <= 512 for x in parts), INVALID)
    return " · ".join(parts)


def execute(action, fields, approved=None):
    wizard.require(action in ACTIONS and re.fullmatch(r"k3d-[a-z0-9-]+", fields["context"]), INVALID)
    step = next(key for key, name in STEPS.items() if name == fields["step"])
    folder = workspace(fields["directory"])
    preserve = fields["preserve"].split()
    wizard.require(len(preserve) <= 32 and all(re.fullmatch(r"[a-z0-9][a-z0-9-]{0,62}", n) for n in preserve), INVALID)
    with target(fields) as (config, identity), tempfile.TemporaryDirectory(prefix="kodex-cleanup-ui-") as directory:
        client = ["--kubectl", shutil.which("kubectl"), "--kubeconfig", config["kubeconfig"], "--context", fields["context"]]
        wizard.require(client[1] and wizard.UID.fullmatch(identity[1]), INVALID)
        if step == "inventory":
            wizard.require(action == "review", INVALID)
            with wizard.lock_directory(folder):
                return collect(config, identity, folder, preserve, client)
        source, source_hash = read(folder / "inventory.json")
        plan, plan_hash = read(folder / "cleanup.json", True)
        wizard.require(plan["schema"] == "kodex.installation-cleanup-plan/v1" and plan["status"] == "OWNERSHIP_CLASSIFIED"
                       and plan["inventoryDigest"] == digest(source) and plan["context"] == fields["context"]
                       and source["clusterUID"] == plan["clusterUID"] == fields["uid"] == identity[1]
                       and plan.get("preservedNamespaces", []) == sorted(preserve), INVALID)
        if plan["sourceSHA"] != identity[2]:
            wizard.require(fields["executor"] == identity[2], INVALID)
        elif fields["executor"]:
            wizard.require(fields["executor"] == identity[2], INVALID)
        header = (f"{STEPS[step]} · {fields['context']} · {identity[1]}\nПлан {plan['digest']}\n"
                  f"Исполнитель {identity[2]}. Исключений оператора {len(preserve)}. ")
        pins = (identity, folder, source_hash, plan_hash)
        scope = Scope("cleanup-" + step, identity[1], plan["digest"])
        rows = []
        if step in ("image-plan", "images"):
            # План образов сам имеет эффект. Установка проверяющей программы требует отдельного согласия.
            helper = Path(directory) / "helper"
            checksum = build_helper(helper)
            images = folder / "images.json"
            journal = folder / "images.jsonl"
            args = [*client, "--cleanup", folder / "cleanup.json", "--cleanup-sha256", plan_hash,
                    "--helper", helper, "--helper-sha256", checksum, "--image-plan", images, "--journal", journal]
            pins += (checksum,)
            if step == "image-plan" and action != "readback":
                wizard.require(not os.path.lexists(images), INVALID)
                rows = [line(node, identifier) for node, identifier in plan["physicalStorage"]["containers"].items()]
                warning = "Будет загружена программа сверки контейнеров. Образы сохранятся. SHA-256 " + checksum

                def apply():
                    result = call("images", "plan", *args)
                    data, _ = read(images, True)
                    wizard.require(result["status"] == "PLANNED" and result["digest"] == data["digest"]
                                   and data["cleanupDigest"] == plan["digest"] and data["helperSHA256"] == checksum, INVALID)
                    return f"Программа загружена. В images.json найдено кандидатов {result['images']}. Образы сохранены."
            else:
                data, image_hash = read(images, True)
                wizard.require(data["cleanupDigest"] == plan["digest"] and data["helperSHA256"] == checksum, INVALID)
                args.extend(["--image-plan-sha256", image_hash])
                pins += (image_hash,)
                if step == "images":
                    scope = Scope("cleanup-images", identity[1], data["digest"])
                if action == "readback":
                    with wizard.lock_directory(folder):
                        check = step == "image-plan"
                        result = call("images", "apply", *args, "--verify-plan" if check else "--observe")
                        wizard.require(result["status"] == ("PLAN_CURRENT" if check else "IMAGES_ABSENT"), INVALID)
                        reconcile(folder, scope, step, "VERIFIED", result, evidence=journal)
                        return ("Состав образов совпадает с планом." if check else "Удаление образов подтверждено.") + "\n" + receipt(folder, scope, STEPS)
                result = call("images", "apply", *args, "--verify-plan")
                wizard.require(result["status"] == "PLAN_CURRENT", INVALID)
                rows = [line(node["name"], item["name"], item["digest"]) for node in data["nodes"] for item in node["delete"]]
                warning = "Указанные ссылки на образы будут удалены без автоматического восстановления."

                def apply():
                    result = call("images", "apply", *args)
                    wizard.require(result["status"] == "COMPLETE" and result["images"] == len(rows), INVALID)
                    return "Удаление образов и сохранность остальных записей подтверждены."
        else:
            journal = folder / "cleanup.jsonl"
            args = [*client, "--phase", step, "--plan", folder / "cleanup.json", "--plan-sha256", plan_hash,
                    "--inventory", folder / "inventory.json", "--inventory-sha256", source_hash,
                    "--journal", journal, "--executor-sha", identity[2]]
            if action == "readback":
                with wizard.lock_directory(folder):
                    result = call("apply", *args, "--observe")
                    wizard.require(result == {"status": "PHASE_ABSENT", "phase": step, "plan": plan["digest"]}, INVALID)
                    reconcile(folder, scope, step, "VERIFIED", result, evidence=journal)
                    return "Цели этапа отсутствуют.\n" + receipt(folder, scope, STEPS)
            output = Path(directory) / "phase.json"
            result = call("apply", *args, "--phase-report", output)
            report, _ = read(output, True)
            wizard.require(result["status"] == "PREFLIGHT_ONLY" and result["phase"] == report["phase"] == step
                           and report["plan"] == plan["digest"] and report["executor"] == identity[2], INVALID)
            pins += (report["digest"],)
            warning = "Подтвердите безвозвратное удаление перечисленных объектов и связанных данных."
            if step == "storage":
                rows = [line(x["node"], x["path"], x["volumeUID"], x["claimUID"]) for x in report["items"]]
                warning = "Содержимое перечисленных томов будет безвозвратно уничтожено. Проверьте независимую копию."
            else:
                proofs = {entry["identity"]["uid"]: entry["proof"]["kind"] for entry in plan["deleteCandidates"]}
                rows = [line(x["resource"], x["namespace"] or "кластер", x["name"], x["uid"], x["resourceVersion"],
                             proofs.get(x["uid"], "пространство установки")) for x in report["items"]]
                wizard.require(result["count"] == len(rows), INVALID)

            def apply():
                result = call("apply", *args, "--execute", "--reviewed-phase-sha256", report["digest"])
                wizard.require(result == {"status": "PHASE_COMPLETE", "phase": step,
                                          "count": 0 if step == "storage" else len(rows)}, INVALID)
                return "Этап завершён. Исполнитель проверил отсутствие целей."
        if not rows:
            wizard.require(action == "review", INVALID)
            return "Для этапа нет объектов. При незавершённой попытке выберите «Сверить результат»."
        review = Plan(step, header + f"Выбрано {len(rows)}. " + warning, pins, tuple(rows))
        if action == "review":
            return review
        wizard.require(prior(folder, scope) is None, "OPERATION_READBACK_REQUIRED")
        return perform(folder, scope, review, approved, apply, evidence=journal)


class CleanupPanel(OperationPanel):
    def __init__(self, parent, context, kubeconfig):
        from tkinter.scrolledtext import ScrolledText
        super().__init__(parent, "Очистка прежней установки", INTRO)
        self.field("step", "Этап", options=list(STEPS.values()))
        self.field("context", "Контекст k3d", initial=context)
        self.field("kubeconfig", "Kubeconfig", initial=kubeconfig, path=True, readonly=True)
        self.field("directory", "Планы и журнал (0700)", path="directory", readonly=True)
        self.field("preserve", "Сохранить пространства через пробел")
        self.field("uid", "Ожидаемый UID kube-system")
        self.field("executor", "SHA сменившегося исполнителя")
        self.preview = ScrolledText(self.page, height=7, width=70, wrap="word", state="disabled")
        self.preview.grid(row=self.page.grid_size()[1], column=0, columnspan=3, sticky="ew")
        self.bind(ACTIONS, execute, INTRO)

    def refresh(self):
        super().refresh()
        readonly = self.values["step"].get() == STEPS["inventory"]
        self.action_buttons["readback"].state(["disabled" if readonly or self.pending else "!disabled"])
        self.preview.configure(state="normal")
        self.preview.delete("1.0", "end")
        if self.approved:
            self.preview.insert("1.0", "\n".join(self.approved.rows))
        self.preview.configure(state="disabled")
