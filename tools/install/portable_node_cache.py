"""План, сохранение архивов и адресная очистка устаревших образов исполнителя на двух узлах."""

import json
import os
import shutil
import sys
import tempfile
from pathlib import Path

import portable_wizard as wizard
from portable_cleanup import Plan, build_helper, line, read
from portable_operation import (INVALID, OperationPanel, Scope, digest, invoke, perform, prior, receipt,
                                reconcile, workspace)
from portable_release_steps import target

STEPS = {"plan": "Подготовить план", "export": "Сохранить архивы OCI", "apply": "Очистить кэш узлов"}
ACTIONS = {"review": "Проверить", "apply": "Выполнить…", "readback": "Сверить результат"}
HINT = ("Только узлы k3d-kodex. Выберите новый личный каталог с запасом места. "
        "Сначала подготовьте план, затем сохраните архивы и только потом очистите кэш. "
        "Для сверки выберите тот же этап и каталог. План действует два часа.")


def cli(mode, args, *extra):
    raw = invoke([sys.executable, "-B", "tools/dev/node-runner-cache.py", mode, *map(str, args), *extra],
                 8100 if mode == "export" else 1150, keep=64 << 10)
    return json.loads(raw, object_pairs_hook=wizard.unique_fields)


def checked_plan(path, identity, checksum):
    plan, fingerprint = read(path)
    wizard.require(plan["schema"] == "kodex.node-runner-cache/v1" and plan["clusterUID"] == identity[1] and
                   plan["source"] == identity[2] and plan["helperSHA256"] == checksum, INVALID)
    return plan, fingerprint


def execute(action, fields, approved=None):
    wizard.require(action in ACTIONS and fields["context"] == "k3d-kodex", INVALID)
    step = next(key for key, label in STEPS.items() if fields["step"] == label)
    folder = workspace(fields["directory"])
    path, journal = folder / "runner-cache.json", folder / "runner-cache.jsonl"
    kubectl = shutil.which("kubectl")
    wizard.require(kubectl and not folder.is_relative_to(wizard.ROOT), INVALID)
    with target(fields) as (config, identity), tempfile.TemporaryDirectory() as temp:
        wizard.require(identity[1] == fields["uid"] and wizard.UID.fullmatch(identity[1]), INVALID)
        helper = Path(temp) / "helper"
        checksum = build_helper(helper)
        args = ["--kubectl", kubectl, "--kubeconfig", config["kubeconfig"], "--context", config["context"],
                "--cluster-uid", identity[1], "--helper", helper, "--helper-sha256", checksum,
                "--plan", path, "--archives", folder, "--journal", journal]
        plan_scope = Scope("node-cache-plan", identity[1], identity[2])
        scope = plan_scope
        pins = (identity, str(folder), checksum)
        header = f"{STEPS[step]} · {config['context']} · {identity[1]}\n"
        if step == "plan" and action != "readback":
            wizard.require(not os.path.lexists(path) and not os.path.lexists(journal), INVALID)
            inspected = cli("inspect", args)
            nodes = inspected["nodes"]
            fingerprint = digest(nodes)
            wizard.require(inspected["status"] == "INSPECTED" and inspected["nodesSHA256"] == fingerprint, INVALID)
            rows = tuple(line(node["name"], node["uid"], node["container"]) for node in nodes)
            details = "Установить на оба узла программу проверки и сохранить план. Образы останутся на месте."
            options = ["--reviewed-nodes-sha256", fingerprint]
        else:
            plan, fingerprint = checked_plan(path, identity, checksum)
            rows = tuple(line(node["name"], image["digest"]) + f" · ссылок {len(image['aliases'])}"
                         for node in plan["nodes"] for image in node["images"])
            node_pin = digest([{k: n[k] for k in ("name", "uid", "container")} for n in plan["nodes"]])
            options = ["--plan-sha256", fingerprint]
            if step != "plan":
                scope = Scope("node-cache-" + step, identity[1], fingerprint)
                wizard.require(wizard.read_json(folder / "runner-cache.pin.json") == {"sha256": fingerprint}, INVALID)
            if action == "readback":
                with wizard.lock_directory(folder):
                    record = prior(folder, scope)
                    if record is None:
                        return receipt(folder, scope, STEPS)
                    result = cli("readback", args, *options, "--phase", step)
                    wizard.require(result["status"] == "OBSERVED" and result["images"] == len(rows), INVALID)
                    remaining = result["remaining"]
                    if step == "plan":
                        # Повторный запуск plan снова установил бы программу на узлы.
                        wizard.require(wizard.read_json(folder / "runner-cache.pin.json") == {"sha256": fingerprint},
                                       INVALID)
                    state = "RESUMABLE" if step == "apply" and remaining else "VERIFIED"
                    reconcile(folder, scope, step, state, result, evidence=node_pin if step == "plan" else fingerprint)
                    if state == "RESUMABLE":
                        return f"Остались ссылки для {remaining} образов. Составьте новый план в другом каталоге."
                    return f"Этап проверен. В плане образов · {len(rows)}. На узлах остались ссылки для {remaining}."
            if not rows:
                return "План не содержит устаревших образов."
            details = (f"Сохранить и проверить архивы OCI ({len(rows)} записей). Образы останутся на месте."
                       if step == "export" else
                       f"Удалить перечисленные ссылки и образы ({len(rows)} записей). Архивы останутся в каталоге.")
            if step == "apply":
                wizard.require(not os.path.lexists(journal), INVALID)
                result = cli("readback", args, *options, "--phase", "export")
                wizard.require(result == {"status": "OBSERVED", "images": len(rows), "remaining": len(rows)}, INVALID)
        review = Plan(step, header + details, pins + (fingerprint,), rows)
        if action == "review":
            return review

        def apply():
            result = cli(step, args, *options)
            if step == "plan":
                data, saved = checked_plan(path, identity, checksum)
                wizard.require(result["status"] == "PLANNED" and result["planSHA256"] == saved and
                               digest([{k: n[k] for k in ("name", "uid", "container")} for n in data["nodes"]])
                               == fingerprint, INVALID)
                wizard.require(wizard.read_json(folder / "runner-cache.pin.json") == {"sha256": saved}, INVALID)
                return f"План сохранён. Образов для архивации · {result['images']}."
            if step == "export":
                wizard.require(result == {"status": "ARCHIVES_VERIFIED", "deletions": 0}, INVALID)
                return "Архивы проверены. Перед удалением проверьте список образов."
            wizard.require(result == {"status": "COMPLETE", "archivesRetained": True}, INVALID)
            return "Исполнитель подтвердил удаление. Архивы сохранены. Сверьте результат."

        def validate():
            wizard.require(not prior(folder, scope), "OPERATION_READBACK_REQUIRED")

        return perform(folder, scope, review, approved, apply, evidence=fingerprint, validate=validate)


class NodeCachePanel(OperationPanel):
    def __init__(self, parent, context, kubeconfig):
        from tkinter.scrolledtext import ScrolledText
        super().__init__(parent, "Кэш исполнителя на узлах", HINT)
        self.field("step", "Этап", options=list(STEPS.values()))
        self.field("context", "Контекст", initial=context)
        self.field("kubeconfig", "Kubeconfig (0600)", path=True, readonly=True, initial=kubeconfig)
        self.field("uid", "Ожидаемый UID kube-system")
        self.field("directory", "План и архивы (0700)", path="directory", readonly=True)
        self.preview = ScrolledText(self.page, height=7, width=80, wrap="word", state="disabled")
        self.preview.grid(row=self.page.grid_size()[1], column=0, columnspan=3, sticky="ew")
        self.bind(ACTIONS, execute, HINT)

    def refresh(self):
        super().refresh()
        self.preview.configure(state="normal")
        self.preview.delete("1.0", "end")
        if self.approved:
            self.preview.insert("1.0", "\n".join(self.approved.rows))
        self.preview.configure(state="disabled")
