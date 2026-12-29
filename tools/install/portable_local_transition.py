"""Адресные переходы профиля локальной разработки с проверкой исходного контекста и чтением результата."""

import json
import re
import sys
import uuid

import portable_wizard as wizard
from portable_local_history import LocalHistory
from portable_operation import (INVALID, OperationPanel, Review, digest, invoke, prior,
                                reconcile, witness, workspace)
from portable_release_steps import target

STEPS = {"initializer": "Обновить допуск томов", "reader": "Восстановить чтение допуска",
         "egress": "Дополнить ключи исходящих соединений", "proxy": "Сверить хранилище сессий"}
ACTIONS = {"review": "Проверить", "apply": "Выполнить…", "readback": "Сверить результат"}
HINTS = {"initializer": "Укажите SHA исходной ревизии правила. Требуются свободный исполнитель и точный предшественник.",
         "reader": "Выберите каталог состояния существующего стенда с закреплённым образом. План действует минуту.",
         "egress": "Выберите каталог состояния с исходными материалами. Существующие ключи должны совпадать.",
         "proxy": "Сверка проверяет сертификаты и готовность хранилища. Создание происходит при запуске стенда."}


def command(config, argv):
    return invoke(argv, 1100, kubeconfig=config["kubeconfig"], keep=16384)


def material(config, folder, mode, *extra):
    return command(config, ["bash", "tools/dev/reconcile-local-material.sh", "--context", config["context"],
                            "--state-directory", str(folder), "--mode", mode + "-runtime-egress-signing", *extra])


def program(step, config, folder, proof, mode, evidence=None):
    if step == "egress":
        if mode == "readback":
            return material(config, folder, "verify")
        return material(config, folder, "upgrade", "--reviewed-state-sha256", proof["pin"])
    path = folder / proof["filename"]
    if step == "initializer":
        argv = [sys.executable, "-B", "tools/dev/transition-runtime-initializer-mounts.py",
                "inspect" if mode == "readback" else mode, "--source-revision", proof["source"],
                "--previous-revision", proof["previous"], "--plan", str(path),
                "--sealed-kubeconfig", config["kubeconfig"]]
        confirm = "APPLY-LOCAL-INITIALIZER-MOUNTS"
    else:
        argv = ["node", "tools/dev/recover-local-image-admission-reader.mjs", mode, "--phase", "reader",
                "--expected-sha", proof["source"], "--source-root", str(wizard.ROOT),
                "--state-directory", str(folder), "--context", config["context"],
                "--output" if mode == "plan" else "--plan", str(path)]
        confirm = "DELIVER-TRUSTED-ADMISSION-RECOVERY-READER"
    if mode != "plan":
        argv.extend(["--reviewed-plan-sha256", proof["pin"]])
    if mode == "apply":
        argv.extend(["--confirm", confirm, "--evidence", str(evidence)])
    return command(config, argv)


def prepare(step, fields, config, identity, folder, approved):
    proof = dict(step=step, source=identity[2], cluster=identity[1])
    if step == "egress":
        status = json.loads(material(config, folder, "inspect"), object_pairs_hook=wizard.unique_fields)
        proof["pin"] = status["pin"]
        wizard.require(wizard.HEX.fullmatch(proof["pin"]) and
                       {status["signing"], status["proxy"]} <= {"present", "absent"}, INVALID)
        updates = [name for key, name in (("signing", "ключ подписи"), ("proxy", "центр сертификации прокси"))
                   if status[key] == "absent"]
        details = ("Добавить " + ", ".join(updates) + ". " if updates else "")
        return proof, details + "Пересчитать список проекций в каталоге материалов без замены прежних ключей."
    if step == "initializer":
        wizard.require(re.fullmatch(r"[a-f0-9]{40}", fields["previous"]), INVALID)
        proof["previous"] = fields["previous"]
    filename = uuid.uuid4().hex + ".transition.json" if approved is None else approved.binding[2]["filename"]
    wizard.require(re.fullmatch(r"[a-f0-9]{32}\.transition\.json", filename), INVALID)
    proof["filename"] = filename
    if approved is None:
        program(step, config, folder, proof, "plan")
    raw = wizard.read_file(folder / filename, 4 << 20, private=True)
    data = json.loads(raw, object_pairs_hook=wizard.unique_fields)
    proof["pin"] = wizard.checksum(raw)
    if step == "initializer":
        wizard.require(data["guards"]["clusterUID"] == identity[1] and data["sourceRevision"] == identity[2] and
                       data["previousRevision"] == proof["previous"], INVALID)
        details = (f"Изменить два правила допуска томов для workspace-init. UID политики {data['policyUID']}\n"
                   f"До {data['beforeSHA256']}\nПосле {data['afterSHA256']}")
    else:
        wizard.require(data["clusterUID"] == identity[1] and data["revision"] == identity[2] and
                       data["source"] == str(wizard.ROOT) and data["phase"] == "reader", INVALID)
        details = (f"Установить образ чтения {data['readerImage']}\n"
                   f"Контроллер {data['controller']['uid']} перестанет принимать новые запуски. "
                   "Действующая политика сохраняется.")
    return proof, details


def execute(action, fields, approved=None):
    wizard.require(action in ACTIONS and fields["context"] == "k3d-kodex", INVALID)
    step = next(key for key, name in STEPS.items() if name == fields["step"])
    with target(fields) as (config, identity):
        wizard.require(identity[1] == fields["uid"], INVALID)
        if step == "proxy":
            wizard.require(action == "review", INVALID)
            command(config, ["node", "tools/dev/reconcile-local-proxy-session-store.mjs",
                             "--context", config["context"], "--mode", "readback"])
            return "Сертификаты, настройки и готовность хранилища сессий подтверждены."
        folder = workspace(fields["directory"])
        wizard.require(not folder.is_relative_to(wizard.ROOT), INVALID)
        history = LocalHistory(folder, "local-" + step, identity[1])
        if action == "readback":
            with wizard.lock_directory(folder):
                group = history.latest()
                record = prior(folder, group) if group else None
                if not record:
                    return "В этом каталоге ещё нет попыток."
                proof = wizard.read_json(folder / (record["attempt"] + ".transition-pin.json"))
                wizard.require(record["evidence"] == witness(digest(proof)) and proof["step"] == step and
                               proof["cluster"] == identity[1] and proof["source"] == identity[2], INVALID)
                result = program(step, config, folder, proof, "readback")
                reconcile(folder, group, step, "VERIFIED", wizard.checksum(result), evidence=digest(proof))
                return "Изменение подтверждено повторной проверкой. Попытка " + record["attempt"]
        wizard.require(action == "review" or isinstance(approved, Review) and approved.action == step, INVALID)
        proof, details = prepare(step, fields, config, identity, folder, approved)
        review = Review(step, f"{config['context']} · {identity[1]}\n{folder}\n{details}",
                        (str(folder), identity, proof))
        if action == "review":
            return review

        def apply(group):
            attempt = prior(folder, group)["attempt"]
            wizard.write_json(folder / (attempt + ".transition-pin.json"), proof)
            program(step, config, folder, proof, "apply", folder / (attempt + ".evidence"))
            program(step, config, folder, proof, "readback")
            return "Применение и повторная проверка завершены. Попытка " + attempt

        return history.perform(digest(proof), review, approved, apply)


class LocalTransitionPanel(OperationPanel):
    def __init__(self, parent, context, kubeconfig):
        super().__init__(parent, "Перенастройка стенда", HINTS["initializer"])
        self.field("step", "Операция", options=list(STEPS.values()))
        self.field("context", "Контекст", initial=context)
        self.field("kubeconfig", "Kubeconfig (0600)", path=True, readonly=True, initial=kubeconfig)
        self.field("uid", "Ожидаемый UID kube-system")
        self.optional = []
        for key, title, opts in (("directory", "Каталог состояния (0700)", dict(path="directory", readonly=True)),
                                  ("previous", "SHA прежней ревизии", {})):
            row = self.page.grid_size()[1]
            self.field(key, title, **opts)
            self.optional.append(self.page.grid_slaves(row=row))
        self.bind(ACTIONS, execute, HINTS["initializer"])

    def invalidate(self, *_):
        step = next(key for key, name in STEPS.items() if name == self.values["step"].get())
        self.info = HINTS[step]
        for controls, visible in zip(self.optional, (step != "proxy", step == "initializer")):
            for control in controls:
                control.grid() if visible else control.grid_remove()
        for key in ("apply", "readback"):
            button = self.action_buttons[key]
            if step == "proxy":
                button.pack_forget()
            elif not button.winfo_manager():
                button.pack(side="left", padx=3)
        super().invalidate()
