"""Проверка точного сетевого назначения и установка SSH Compose на выделенном узле."""

import json
import os
import sys

import portable_wizard as wizard
from portable_maintenance import DocumentPanel
from portable_operation import INVALID, Review, Scope, digest, invoke, perform, receipt, reconcile, workspace

STEPS = {"policy": "Сохранить сетевое правило", "plan": "Подготовить план узла",
         "install": "Установить SSH Compose", "revoke": "Отозвать доступ и остановить службы"}
ACTIONS = {"review": "Проверить", "apply": "Выполнить…", "readback": "Сверить результат"}
TITLES = {"connection": "Описание подключения", "owner-keys": "Открытые ключи владельца",
          "authorized-key": "Открытый ключ SSH", "plan": "Согласованный план", "helper": "Проверенная программа узла"}
INPUTS = {"policy": ("connection",), "plan": ("connection", "owner-keys", "authorized-key"),
          "install": ("plan", "helper"), "revoke": ("plan",)}
HELP = ("Подготовьте файлы на рабочем месте. Установка и отзыв выполняются только на выделенном узле с правами root. "
        "Сверьте отпечаток по независимому каналу. Мастер не открывает SSH-соединение.")
TOOLS = wizard.ROOT / "tools/ssh-compose"


def cli(tool, mode, *args):
    return invoke([sys.executable, "-B", str(TOOLS / (tool + ".py")), mode, *map(str, args)], 280, keep=65536)


def decode(raw):
    return json.loads(raw, object_pairs_hook=wizard.unique_fields)


def execute(action, fields, approved=None):
    step = next(key for key, label in STEPS.items() if label == fields["step"])
    wizard.require(action in ACTIONS, INVALID)
    folder = workspace(fields["directory"])
    host = step in ("install", "revoke")
    wizard.require(host or action != "readback", INVALID)
    if host:
        wizard.require(os.geteuid() == 0, INVALID)
    paths = {key: wizard.path_of(fields[key]) for key in INPUTS[step] if key != "helper" or action != "readback"}
    wizard.require(all(path.resolve(strict=True) == path and path.is_file() for path in paths.values()), INVALID)

    def inputs():
        return {key: wizard.checksum(wizard.read_file(path, (32 << 20) if key == "helper" else 65536))
                for key, path in paths.items()}

    pins = inputs()
    expected = fields.get("digest", "")
    if step != "policy":
        wizard.require(wizard.HEX.fullmatch(expected), INVALID)
    if not host:
        flags = [value for key, path in paths.items() for value in ("--" + key, path)]
        if step == "plan":
            data = decode(cli("target", "bootstrap-plan", *flags, "--helper-sha256", expected))
            info = data["target"]
            summary = (f"{info['repository']} · {info['address']} · пользователь {info['user']}\n"
                       f"Локальный порт {info['publishedPort']} · SHA-256 плана {data['digest']}")
            key = data["digest"]
        else:
            data = decode(cli("target", "network-policy", *flags))
            destination = data["spec"]["egress"][0]["to"][0]["ipBlock"]["cidr"]
            summary = "Исходящий доступ integration-worker к " + destination + " по TCP 22."
            key = digest(data)
        file = folder / ("ssh-" + step + "-" + key + ".json")
        summary += f"\nБудет записан файл {file.name}. Установка и изменение сети не выполняются."
        review = Review(step, summary, (paths, pins, key, file))
        if action == "review":
            return review
        wizard.require(review == approved and pins == inputs(), INVALID)
        with wizard.lock_directory(folder):
            if not os.path.lexists(file):
                wizard.write_json(file, data)
            wizard.require(wizard.read_json(file) == data, INVALID)
            return "Файл проверен · " + file.name

    plan = decode(wizard.read_file(paths["plan"], 32768))
    wizard.require(plan["digest"] == expected == digest({k: v for k, v in plan.items() if k != "digest"}), INVALID)
    info = plan["target"]
    options = ["--plan", paths["plan"], "--expected-digest", expected]
    scope = Scope("compose-" + step, info["ref"], expected)

    def readback():
        raw = (cli("bootstrap", "readback", *options, "--verify-access") if step == "install"
               else cli("bootstrap", "rollback-readback", *options))
        result = decode(raw)
        wizard.require(result["state"] == ("INSTALLED" if step == "install" else "ROLLED_BACK")
                       and result["targetRef"] == info["ref"] and result["planDigest"] == expected, INVALID)
        return result

    message = ("Ключ доступа, выделенная учётная запись и службы проверены." if step == "install"
               else "Ключ отозван, службы остановлены. Журнал и рабочие данные сохранены.")
    if action == "readback":
        with wizard.lock_directory(folder):
            reconcile(folder, scope, step, "VERIFIED", readback())
            return message + "\n" + receipt(folder, scope, STEPS)
    if step == "install":
        options.extend(["--helper", paths["helper"]])
        wizard.require(pins["helper"] == plan["helperSha256"] and
                       cli("bootstrap", "preflight", *options).strip() == b"SSH Compose bootstrap preflight passed", INVALID)
        change = ("Будут созданы отдельный пользователь, ограниченный доступ по ключу, служба Docker без прав root "
                  f"и автозапуск. Порт на узле {info['publishedPort']}. Образ {info['runtimeImage']}")
    else:
        status = decode(cli("bootstrap", "rollback-preflight", *options))
        wizard.require(status["state"] == "ROLLBACK_READY" and status["targetRef"] == info["ref"]
                       and status["planDigest"] == expected and type(status["uid"]) is int and status["uid"] > 0, INVALID)
        options.extend(["--reviewed-uid", status["uid"]])
        change = f"Ключ UID {status['uid']} будет отозван. Службы пользователя остановятся. Данные и журнал сохранятся."
    review = Review(step, f"{info['repository']} · {info['user']}@{info['address']} · {info['ref']}\n{change}\nПлан {expected}",
                    (options, pins, folder))
    if action == "review":
        return review

    def apply():
        raw = decode(cli("bootstrap", "apply" if step == "install" else "rollback", *options))
        wizard.require(raw["targetRef"] == info["ref"] and raw["state"] == ("INSTALLED" if step == "install" else "ROLLED_BACK"), INVALID)
        readback()
        return message

    return perform(folder, scope, review, approved, apply, validate=lambda: wizard.require(inputs() == pins, INVALID))


class ComposePanel(DocumentPanel):
    def __init__(self, parent):
        super().__init__(parent, "Узел SSH Compose", HELP)
        self.field("step", "Операция", options=list(STEPS.values()))
        self.field("directory", "Личный каталог (0700)", path="directory", readonly=True)
        index = self.page.grid_size()[1]
        self.field("digest", "SHA-256")
        self.label = self.page.grid_slaves(row=index, column=0)[0]
        self.digest_row = self.page.grid_slaves(row=index)
        self.document_list()
        self.bind(ACTIONS, execute, HELP)

    def invalidate(self, *_):
        step = next(key for key, label in STEPS.items() if self.values["step"].get() == label)
        for widget in self.digest_row:
            widget.grid_remove() if step == "policy" else widget.grid()
        self.label.configure(text="SHA-256 проверенной программы" if step == "plan" else "SHA-256 согласованного плана")
        self.show_documents(INPUTS[step], (), TITLES)
        super().invalidate()

    def refresh(self):
        super().refresh()
        ready = self.values["step"].get() in (STEPS["install"], STEPS["revoke"])
        self.action_buttons["readback"].state(["!disabled" if ready and not self.pending else "disabled"])
