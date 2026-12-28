"""Проверка парной поставки в окне изоляции клиентского API."""

from dataclasses import dataclass
import json
from pathlib import Path
import re
import tempfile
import uuid

import portable_wizard as wizard
from portable_keys import directory, location, run
from portable_kubernetes import Panel
from portable_policy import fingerprint

ACTIONS = {"plan": "Собрать план…", "status": "Повторно сверить план…", "terminal-status": "Сверить итог…"}
COMPONENTS = ("control-plane", "integration-gateway")
TERMINAL = "terminal-status"
INVALID = "PAIRED_RELEASE_EVIDENCE_INVALID"
FAILED = ("Результат не подтверждён. Сверьте права, установку, чистоту исходников, план и полноту журналов. "
          "Если связь прервалась, повторите чтение в новый файл. Передачу трафика по такому отчёту начинать нельзя.")
MAX_BYTES = 4 << 20
CLI = wizard.ROOT / "tools/release/paired-token-release-cli.mjs"


@dataclass(frozen=True)
class Review:
    action: str
    details: str
    binding: tuple


def identifiers(manifest):
    components = manifest["components"]
    wizard.require([item["name"] for item in components] == list(COMPONENTS), INVALID)
    return [item["uid"] for item in components]


def readback(output, raw, manifest, action):
    """Показывает только закрытые состояния и сверенные идентификаторы обеих служб."""
    summary = json.loads(raw, object_pairs_hook=wizard.unique_fields)
    result = json.loads(wizard.read_file(output, MAX_BYTES, private=True), object_pairs_hook=wizard.unique_fields)
    if action == TERMINAL:
        body = result
        wizard.require(result["schema"] == "kodex.paired-same-schema-api-terminal/v1" and
                       summary["state"] == result["phase"] == "ISOLATED_API_READY" and
                       result["targetSHA256"] == fingerprint(manifest["target"]) and
                       result["releaseReadiness"] == "BLOCKED_NATIVE_RESTORE_CONSUMER_UNBOUND" and
                       summary["terminalSHA256"] == fingerprint(result), INVALID)
        message = "На момент сверки API доступен только в изоляции. Возврат трафика заблокирован."
    else:
        body = result["plan"]
        wizard.require(result["schema"] == "kodex.paired-token-release-record/v1" and
                       body["schema"] == "kodex.paired-token-release-plan/v1" and
                       body["target"] == manifest["target"] and
                       summary["state"] == body["state"] == "PLAN_ONLY" and
                       body["releaseReadiness"] == "BLOCKED_LIFECYCLE_NOT_IMPLEMENTED" and
                       summary["planSHA256"] == fingerprint(body), INVALID)
        message = ("План собран." if action == "plan" else "Исходный план подтверждён.")
        message += " Обновление служб заблокировано."
    wizard.require(summary["releaseReadiness"] == body["releaseReadiness"] and
                   body["sourceSHA"] == manifest["sourceSHA"] and body["manifestSHA256"] == fingerprint(manifest) and
                   identifiers(body) == identifiers(manifest) and re.fullmatch(r"[a-f0-9]{40}", result["executorSHA"]),
                   INVALID)
    lines = [message, f"Исходники · {body['sourceSHA']}", f"Исполнитель · {result['executorSHA']}"]
    for row in body["components"]:
        digest = row["imageRef"].split("@sha256:")[-1]
        wizard.require(wizard.HEX.fullmatch(digest), INVALID)
        lines.append(f"{row['name']} · {row['uid']}\nSHA-256 · {digest}")
    lines.append(f"Закрытый отчёт · {output.name}")
    return "\n".join(lines)


def inspect(action, fields, approved=None):
    wizard.require(action in ACTIONS and wizard.CONTEXT_NAME.fullmatch(fields["context"]), INVALID)
    folder = directory(fields)
    wizard.require(folder.resolve() == folder, INVALID)
    source = wizard.input_bytes(fields, "input", MAX_BYTES, private=True)
    manifest = json.loads(source, object_pairs_hook=wizard.unique_fields)["manifest"]
    target = manifest["target"]
    names = identifiers(manifest)
    wizard.require(target["context"] == fields["context"] and re.fullmatch(r"[a-f0-9]{40}", manifest["sourceSHA"]) and
                   all(str(uuid.UUID(value)) == value for value in [target["clusterUID"], target["namespaceUID"],
                                                                    target["installationUID"], *names]), INVALID)
    config = {name: fields[name] for name in ("context", "kubeconfig")}
    inputs = []
    if action != "plan":
        inputs.append("plan")
    if action == TERMINAL:
        inputs.extend(("effect-journal", "open-plan", "open-evidence"))
    with wizard.sealed_connection(config) as (pinned, hashes):
        view = json.loads(wizard.read_file(Path(pinned["kubeconfig"]), 8 << 20, private=True))
        wizard.require(not any("exec" in row["user"] or "auth-provider" in row["user"] for row in view["users"]),
                       "STATIC_KUBECONFIG_REQUIRED")
        evidence = {key: wizard.input_bytes(fields, key, MAX_BYTES, private=True) for key in inputs}
        details = (f"Только чтение. Создать новый закрытый отчёт в {folder}.\n"
                   f"Контекст · {target['context']}\nКластер · {target['clusterUID']}\n"
                   f"Установка · {target['installationUID']}\nИсходники · {manifest['sourceSHA']}\n"
                   f"Control Plane · {names[0]}\nIntegration Gateway · {names[1]}")
        review = Review(action, details, (hashes, location(folder), wizard.checksum(source),
                                        tuple(wizard.checksum(raw) for raw in evidence.values())))
        if approved is None:
            return review
        wizard.require(review == approved, "PAIRED_RELEASE_PLAN_CHANGED")
        output = folder / f"paired-{action}-{uuid.uuid4().hex}.json"
        with tempfile.TemporaryDirectory(dir=folder) as temp:
            path = Path(temp) / "input.json"
            path.touch(mode=0o600)
            path.write_bytes(source)
            command = ["node", str(CLI), action, "--input", str(path),
                       "--kubeconfig", pinned["kubeconfig"], "--output", str(output)]
            for key in inputs:
                # CLI повторно открывает оригинал журнала для контроля его неизменности.
                command.extend(("--" + key, fields[key]))
            raw = run(command, timeout=210)
        wizard.require(wizard.input_bytes(fields, "input", MAX_BYTES, private=True) == source and
                       all(wizard.input_bytes(fields, key, MAX_BYTES, private=True) == evidence[key] for key in inputs),
                       INVALID)
        return readback(output, raw, manifest, action), output


class PairedReleasePanel(Panel):
    def __init__(self, parent, context, kubeconfig):
        super().__init__(parent, "Сверка парного обновления",
                         "Control Plane и Integration Gateway при изоляции API. Укажите файл описания поставки. "
                         "Для повторной проверки выберите сохранённый план, для итога добавьте три файла подтверждений.")
        self.field("directory", "Каталог отчётов (0700)", path="directory", readonly=True)
        self.field("context", "Контекст Kubernetes", initial=context)
        self.field("kubeconfig", "Kubeconfig (0600)", path=True, readonly=True, initial=kubeconfig)
        for key, label in (("input", "Описание поставки (JSON)"), ("plan", "Сохранённый план"),
                           ("effect-journal", "Журнал перехода"), ("open-plan", "План запуска API"),
                           ("open-evidence", "Журнал запуска API")):
            self.field(key, label, path=True, readonly=True)
        self.actions = self.buttons(ACTIONS, self.start)
        for value in self.values.values():
            value.trace_add("write", lambda *_: self.status.set("Параметры изменены. Выполните новую сверку."))

    def start(self, action):
        from tkinter import messagebox
        fields = self.fields()

        def finish(result):
            message, output = result
            if action == "plan":
                self.values["plan"].set(str(output))
            self.status.set(message)

        def confirm(review):
            if not messagebox.askokcancel(ACTIONS[action], review.details, parent=self.window, default="cancel"):
                self.status.set("Проверка отменена до обращения к установке.")
                return
            self.run(lambda: inspect(action, fields, review), finish, FAILED,
                     "Сверка пары служб, журналов и состояния установки. Проверка может занять до четырёх минут.")

        self.run(lambda: inspect(action, fields), confirm, FAILED, "Проверка локальных файлов и назначения…")
