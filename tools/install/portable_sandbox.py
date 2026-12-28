"""Адресная смена профиля изоляции поставщика штатным исполнителем установки."""

from dataclasses import dataclass
import os
import re
from types import SimpleNamespace

import yaml

import bootstrap_completion as receipts
import portable_wizard as wizard
import provider_sandbox_transition as transition
from portable_kubernetes import Panel

ACTIONS = {"plan": "Подготовить план", "apply": "Применить…",
           "readback": "Сверить состояние", "resume": "Продолжить…"}
MODES = {"enable": "Включить kodex-provider-runtime", "disable": "Отключить профиль AppArmor",
         "reconcile": "Согласовать политику образов"}
RECEIPTS = ("Только исходная квитанция", "Разрешить сверенную историческую квитанцию")
FAILED = ("Результат не подтверждён. Сохраните каталог и сверьте состояние перед продолжением. "
          "Проверьте права, манифесты и отсутствие активных запусков.")
RESUMABLE = {"PROVIDER_PROFILE_NOT_READY_RECONCILIATION_REQUIRED",
             "PROVIDER_PROFILE_DESIRED_OBSERVED_RECONCILIATION_REQUIRED"}


@dataclass(frozen=True)
class Review:
    message: str
    details: str
    action: str = ""
    binding: tuple = ()


def candidate(previous, mode, directory, create):
    profile = transition.profile
    desired = (profile.reconcile_policy(previous) if mode == "reconcile"
               else profile.transform(previous, profile.PROFILE if mode == "enable" else ""))
    profile.transition(previous, desired, mode == "reconcile")
    path = directory / "candidate.yaml"
    raw = yaml.safe_dump_all(desired, sort_keys=False).encode()
    wizard.require(len(raw) <= 16 << 20, "CANDIDATE_TOO_LARGE")
    if create and not os.path.lexists(path):
        with os.fdopen(os.open(path, os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW | os.O_WRONLY, 0o600), "wb") as file:
            file.write(raw)
            file.flush()
            os.fsync(file.fileno())
        wizard.sync_directory(directory)
    content = receipts.private_bytes(path, 16 << 20)
    digest = wizard.checksum(content)
    wizard.require(transition.read_render(path, digest) == desired, "CANDIDATE_CHANGED")
    return desired, digest


def inputs(fields, directory, action):
    mode = fields["mode"]
    wizard.require(mode in MODES and fields["receipt_policy"] in RECEIPTS, "INVALID_PROFILE")
    previous = transition.read_render(wizard.path_of(fields["previous"]), fields["previous_sha"])
    receipt = receipts.from_arguments(SimpleNamespace(
        bootstrap_completion_receipt=wizard.path_of(fields["receipt"]) if fields["receipt"] else None,
        bootstrap_completion_sha256=fields["receipt_sha"],
        allow_reconciled_bootstrap_completion=fields["receipt_policy"] == RECEIPTS[1]))
    receipts.verify_render_pin(receipt, fields["previous_sha"])
    heads = None
    if fields["heads"] or fields["heads_sha"]:
        wizard.require(mode == "reconcile" and fields["heads"] and fields["heads_sha"], "UNEXPECTED_SCHEMA_HEADS")
        heads = receipts.pinned_json(wizard.path_of(fields["heads"]), fields["heads_sha"], 4096)
    desired, digest = candidate(previous, mode, directory, action == "plan")
    identity = {"context": fields["context"], "kubeconfig": fields["kubeconfig"],
                "previous_render_sha256": fields["previous_sha"], "render_sha256": digest,
                "image_policy_sha256": transition.profile.source_policy(previous)["data"]["policySHA256"]}
    return previous, desired, receipt, heads, identity


def evidence(directory):
    return tuple((name, wizard.checksum(receipts.private_bytes(directory / name)))
                 for name in ("plan.json", "operation.json", "readback.json") if os.path.lexists(directory / name))


def execute(action, fields, approved=None):
    wizard.require(action in ACTIONS and re.fullmatch("[A-Za-z0-9._:-]{1,128}", fields["context"]), "INVALID_CONTEXT")
    directory = wizard.path_of(fields["directory"])
    wizard.private_directory(directory)
    config = {key: fields[key] for key in ("context", "kubeconfig")}
    with transition.state_lock(directory), wizard.sealed_connection(config) as (pinned, fingerprints):
        started = os.path.lexists(directory / "operation.json")
        writing = action in ("apply", "resume")
        if action == "plan":
            wizard.require(not started, "READBACK_REQUIRED")
        previous, desired, receipt, heads, identity = inputs(fields, directory, action)
        binding = (tuple(sorted(fields.items())), fingerprints, identity["render_sha256"])
        if writing:
            wizard.require(approved and action == approved.action and started == (action == "resume") and
                           approved.binding == (*binding, evidence(directory)), "APPROVAL_CHANGED")
        result = transition.execute(transition.State(pinned["context"], wizard.path_of(pinned["kubeconfig"])),
                                    previous, desired, directory, "apply" if writing else action, identity,
                                    completion=receipt, maintenance=writing, resume=action == "resume",
                                    reconcile=fields["mode"] == "reconcile", schema_heads=heads)
        phase = result["phase"]
        target = result["identity"]["namespace_uids"]["kube-system"]
        wizard.require(wizard.UID.fullmatch(target), "CLUSTER_IDENTITY_REJECTED")
        details = (f"{MODES[fields['mode']]} · {config['context']} · {target}\n"
                   f"Исходный SHA-256 · {fields['previous_sha']}\n"
                   f"Кандидат SHA-256 · {identity['render_sha256']}\n"
                   "Область перехода · проекция ConfigMap, правило допуска и Deployment runtime-controller.")
        if fields["mode"] == "reconcile":
            details += " Переход требует остановки контроллера до согласования политики."
        if fields["mode"] == "disable":
            details += " Новые запуски потеряют защиту профиля kodex-provider-runtime."
        if phase == "PROVIDER_PROFILE_PLAN":
            wizard.require(action == "plan" and result["server_dry_run"] == "PASS", "PLAN_REQUIRED")
            return Review("Проверка плана на сервере пройдена.", details, "apply", (*binding, evidence(directory)))
        if phase in RESUMABLE and started and action == "readback":
            return Review("Переход прерван. После проверки можно явно продолжить.", details,
                          "resume", (*binding, evidence(directory)))
        if phase == "PROVIDER_PROFILE_APPLIED":
            return Review("Переход подтверждён. Проверьте запуск поставщика в Control Center.", details)
        if phase == "PROVIDER_PROFILE_ALREADY_OBSERVED":
            return Review("Целевой профиль уже наблюдается. Записи не повторялись.", details)
        return Review("Готовность не подтверждена. Проверьте исходную установку и каталог операции.", details)


class SandboxPanel(Panel):
    def __init__(self, parent, context, kubeconfig):
        super().__init__(parent, "Изоляция поставщика",
                         "Укажите прежний манифест и отдельный каталог. Подготовка создаст candidate.yaml "
                         "и проверит план на сервере. Квитанцию и версии схем выбирайте при необходимости.")
        self.field("mode", "Изменение", options=tuple(MODES.values()))
        self.field("context", "Контекст", initial=context)
        self.field("kubeconfig", "Kubeconfig (0600)", path=True, readonly=True, initial=kubeconfig)
        self.field("directory", "Каталог операции (0700)", path="directory", readonly=True)
        for key, title in (("previous", "Прежний манифест"), ("receipt", "Квитанция установки"),
                           ("heads", "Версии схем для согласования")):
            self.field(key, title, path=True, readonly=True)
            self.field(key + "_sha", "SHA-256 из ведомости")
        self.field("receipt_policy", "Историческая квитанция", options=RECEIPTS)
        self.actions = self.buttons(ACTIONS, self.start)
        self.approved = None
        for value in self.values.values():
            value.trace_add("write", self.invalidate)
        self.refresh()

    def invalidate(self, *_):
        self.approved = None
        self.status.set("Параметры изменены. Подготовьте план или сверьте прерванную операцию.")
        self.refresh()

    def refresh(self):
        for action in ("apply", "resume"):
            allowed = self.approved and self.approved.action == action and not self.pending
            self.actions[action].state(["!disabled" if allowed else "disabled"])

    def start(self, action):
        from tkinter import messagebox
        fields = self.fields()
        fields["mode"] = next(key for key, value in MODES.items() if value == fields["mode"])
        approved = self.approved
        if action in ("apply", "resume"):
            if not approved or approved.action != action or not messagebox.askokcancel(
                    ACTIONS[action], approved.details + "\nПодтвердите резервную копию, готовность узлов и "
                    "окно обслуживания с остановленными запусками, расписаниями и вебхуками.",
                    default="cancel", parent=self.window):
                return

        def done(review):
            self.approved = review if review.action else None
            self.status.set(review.message + "\n" + review.details)
            self.refresh()

        self.approved = None
        self.run(lambda: execute(action, fields, approved), done, FAILED,
                 "Проверка состояния и блокировок. При применении ожидается готовность контроллера…")
